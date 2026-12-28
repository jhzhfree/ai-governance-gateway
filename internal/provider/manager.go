package provider

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jhzhfree/ai-governance-gateway/internal/identity"
)

var ErrConfigurationConflict = errors.New("provider configuration revision conflict")
var ErrConfigurationInvalid = errors.New("provider configuration invalid or required credential unavailable")

// Routing supplies immutable route snapshots; a published change never mutates an in-flight route.
type Routing interface {
	Find(string) (*Route, bool)
	Models() []ModelInfo
	Ready() bool
}

type SupplierStatus struct {
	ID                   string `json:"id"`
	Region               string `json:"region"`
	Endpoint             string `json:"endpoint"`
	KeyEnvironment       string `json:"key_environment"`
	CredentialConfigured bool   `json:"credential_configured"`
	CredentialRevision   int64  `json:"credential_revision"`
	CredentialSource     string `json:"credential_source"`
}
type ConfigurationStatus struct {
	ApprovalRequired       bool             `json:"approval_required"`
	CredentialStorageReady bool             `json:"credential_storage_ready"`
	Managed                bool             `json:"managed"`
	CanManage              bool             `json:"can_manage"`
	Revision               int64            `json:"revision"`
	Ready                  bool             `json:"ready"`
	Suppliers              []SupplierStatus `json:"suppliers"`
	Models                 []ModelInfo      `json:"models"`
	Configuration          *Config          `json:"configuration,omitempty"`
}

// Manager reads the database on every acquisition: no stale local cache or plaintext secret persistence.
// Only deployment-bound OIDC principals can publish a platform-wide configuration.
type Manager struct {
	review        *reviewPolicy
	approved      map[string]Model
	deployment    Residency
	pool          *pgxpool.Pool
	getenv        func(string) string
	transport     *http.Client
	administrator identity.Principal
}

func NewManager(pool *pgxpool.Pool, getenv func(string) string, transport *http.Client, administrator identity.Principal) *Manager {
	return &Manager{pool: pool, getenv: getenv, transport: transport, administrator: administrator}
}

// WithApproval pins a deployment operator's reviewed routes independently of database edits.
// The approval contains no credentials. Their validity remains a separate dispatch check.
func (m *Manager) WithApproval(cfg Config) (*Manager, error) {
	if _, err := New(cfg, func(string) string { return "validation-only" }, nil); err != nil {
		return nil, err
	}
	locked := *m
	locked.approved = make(map[string]Model, len(cfg.Models))
	locked.deployment = cfg.DeploymentResidency
	locked.deployment.ExpiresAt = locked.deployment.ExpiresAt.UTC()
	for _, model := range cfg.Models {
		if model.AccountRef == "" {
			return nil, errors.New("approved routes require complete resource registration")
		}
		model.Residency.ExpiresAt = model.Residency.ExpiresAt.UTC()
		locked.approved[model.ID] = model
	}
	return &locked, nil
}

func (m *Manager) catalog(cfg Config, getter func(string) string) (*Catalog, error) {
	if m.approved != nil {
		deployment := cfg.DeploymentResidency
		deployment.ExpiresAt = deployment.ExpiresAt.UTC()
		if deployment != m.deployment {
			return nil, ErrConfigurationInvalid
		}
		for _, model := range cfg.Models {
			model.Residency.ExpiresAt = model.Residency.ExpiresAt.UTC()
			if allowed, ok := m.approved[model.ID]; !ok || allowed != model {
				return nil, ErrConfigurationInvalid
			}
		}
	}
	return New(cfg, getter, m.transport)
}

func (m *Manager) CanManage(p identity.Principal) bool {
	return m != nil && m.administrator.Issuer != "" && m.administrator.Subject != "" && m.administrator == p
}
func (m *Manager) read(ctx context.Context) (cfg Config, revision int64, err error) {
	var raw []byte
	err = m.pool.QueryRow(ctx, `SELECT configuration,revision FROM provider_configuration WHERE singleton=true`).Scan(&raw, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Config{}, 0, nil
	}
	if err != nil {
		return cfg, 0, err
	}
	cfg, err = DecodeConfig(raw)
	return
}
func (m *Manager) snapshot() *Catalog {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cfg, rev, err := m.read(ctx)
	if err != nil || rev == 0 {
		return nil
	}
	getter, _, err := m.credentials(ctx, m.pool)
	if err != nil {
		return nil
	}
	c, err := m.catalog(cfg, getter)
	if err != nil {
		return nil
	}
	return c
}
func (m *Manager) Find(id string) (*Route, bool) { return m.snapshot().Find(id) }
func (m *Manager) Models() []ModelInfo           { return m.snapshot().Models() }
func (m *Manager) Ready() bool                   { return m.snapshot().Ready() }
func (m *Manager) Status(ctx context.Context, p identity.Principal) (ConfigurationStatus, error) {
	cfg, rev, err := m.read(ctx)
	if err != nil {
		return ConfigurationStatus{}, err
	}
	status := ConfigurationStatus{ApprovalRequired: m.approved != nil, Managed: true, CanManage: m.CanManage(p), Revision: rev, Models: []ModelInfo{}, Suppliers: []SupplierStatus{}}
	_, _, keyErr := m.encryptionKeys()
	status.CredentialStorageReady = keyErr == nil
	getter, metadata, credentialErr := m.credentials(ctx, m.pool)
	if credentialErr != nil {
		getter = func(string) string { return "" }
		metadata = map[string]credentialMetadata{}
		rows, e := m.pool.Query(ctx, `SELECT provider,revision FROM provider_credentials`)
		if e != nil {
			return ConfigurationStatus{}, e
		}
		for rows.Next() {
			var id string
			var revision int64
			if e := rows.Scan(&id, &revision); e != nil {
				rows.Close()
				return ConfigurationStatus{}, e
			}
			metadata[id] = credentialMetadata{revision: revision, source: "unavailable"}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return ConfigurationStatus{}, e
		}
	}
	for _, profile := range Profiles() {
		info := metadata[profile.ID]
		status.Suppliers = append(status.Suppliers, SupplierStatus{ID: profile.ID, Region: profile.Region, Endpoint: profile.Endpoint, KeyEnvironment: profile.KeyEnvironment, CredentialConfigured: info.configured, CredentialRevision: info.revision, CredentialSource: info.source})
	}
	if rev > 0 {
		if c, e := m.catalog(cfg, getter); e == nil {
			status.Ready = c.Ready()
			status.Models = c.Models()
		}
	}
	if status.CanManage && rev > 0 {
		status.Configuration = &cfg
	}
	return status, nil
}
func (m *Manager) Publish(ctx context.Context, p identity.Principal, expected int64, cfg Config) error {
	if !m.CanManage(p) {
		return identity.ErrForbidden
	}
	if expected < 0 || expected >= MaxAmount {
		return ErrConfigurationInvalid
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return ErrConfigurationInvalid
	}
	digest := sha256.Sum256(raw)
	var receipt approvalReceipt
	if m.review != nil {
		receipt, err = m.review.verify(expected, raw)
		if err != nil {
			return err
		}
	}
	err = pgx.BeginFunc(ctx, m.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(817349160125)`); err != nil {
			return err
		}
		var revision int64
		err := tx.QueryRow(ctx, `SELECT revision FROM provider_configuration WHERE singleton=true FOR UPDATE`).Scan(&revision)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if revision != expected {
			return ErrConfigurationConflict
		}
		// Serialize approval and credential checks with rotations, including initial provisioning.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(817349160126)`); err != nil {
			return err
		}
		getter, _, err := m.credentials(ctx, tx)
		if err != nil {
			return ErrCredentialStorageUnavailable
		}
		if _, err = m.catalog(cfg, getter); err != nil {
			return ErrConfigurationInvalid
		}
		if m.review != nil {
			var now time.Time
			if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
				return err
			}
			if !now.Before(receipt.expires) {
				return ErrConfigurationInvalid
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO provider_configuration(singleton,revision,configuration) VALUES(true,$1,$2) ON CONFLICT(singleton) DO UPDATE SET revision=EXCLUDED.revision,configuration=EXCLUDED.configuration,updated_at=now()`, revision+1, raw); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO provider_configuration_events(revision,actor_issuer,actor_subject,digest,configuration) VALUES($1,$2,$3,$4,$5)`, revision+1, p.Issuer, p.Subject, digest[:], raw)
		return err
	})
	if err == nil && m.review != nil {
		log.Printf("event=provider_review_applied scope=%s revision=%d ticket=%s reviewer_sha256=%x review_sha256=%x configuration_sha256=%x", m.review.scope, expected+1, receipt.ticket, sha256.Sum256(m.review.key), receipt.digest, digest)
	}
	return err
}

// ModelsIn reuses a control transaction's connection instead of acquiring a
// nested pool connection. This keeps authorization usable with a one-slot pool.
func (m *Manager) ModelsIn(ctx context.Context, tx pgx.Tx) []ModelInfo {
	if tx == nil {
		return m.Models()
	}
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT configuration FROM provider_configuration WHERE singleton=true`).Scan(&raw); err != nil {
		return []ModelInfo{}
	}
	cfg, err := DecodeConfig(raw)
	if err != nil {
		return []ModelInfo{}
	}
	getter, _, err := m.credentials(ctx, tx)
	if err != nil {
		return []ModelInfo{}
	}
	catalog, err := m.catalog(cfg, getter)
	if err != nil {
		return []ModelInfo{}
	}
	return catalog.Models()
}
