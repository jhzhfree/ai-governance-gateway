package security

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type alert struct {
	Tenant   string    `json:"tenant"`
	ID       string    `json:"incident_id"`
	Created  time.Time `json:"created"`
	Category string    `json:"category"`
	Reason   string    `json:"reason"`
	Severity string    `json:"severity"`
	Attempt  int       `json:"-"`
}

const notifyInsert = `INSERT INTO sec_event(id,tenant,actor,agent,stage,result)
 VALUES($1,$2,'guardrails-notify','','webhook/'||$3,
 jsonb_build_object('decision','NOTIFY','status',$4::text,'attempt',$5::int,'decision_id',$1::text))`

var errNotify = errors.New("notification batch incomplete; inspect tenant delivery status")

// Notify processes one bounded batch per scheduler invocation. No HTTP input
// controls the destination or secret. A tenant has one logical subscription.
func Notify(ctx context.Context, db *pgxpool.Pool, env func(string) string) error {
	return notify(ctx, db, env, alertClient())
}

func alertClient() *http.Client {
	return &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func notify(ctx context.Context, db *pgxpool.Pool, env func(string) string, c *http.Client) error {
	tenant, url, key := env("SEC_ALERT_TENANT"), env("SEC_ALERT_URL"), env("SEC_ALERT_SECRET")
	since, err := time.Parse(time.RFC3339, env("SEC_ALERT_SINCE"))
	if err != nil || !agentID.MatchString(tenant) || !strings.HasPrefix(url, "https://") || !safeEndpoint(url) || len(strings.TrimSpace(key)) < 32 {
		return errors.New("invalid SEC_ALERT_TENANT, URL, SECRET or SINCE")
	}
	batch, err := claimAlerts(ctx, db, tenant, since)
	if err != nil {
		return errNotify
	}
	var failed bool
	for _, a := range batch {
		if ctx.Err() != nil {
			return errNotify
		}
		status := "SENT"
		if !postAlert(ctx, c, url, key, a) {
			failed = true
			status = "RETRY"
			if a.Attempt >= 3 {
				status = "FAILED"
			}
		}
		if _, err = db.Exec(ctx, notifyInsert, rand.Text(), tenant, a.ID, status, a.Attempt); err != nil {
			return errNotify
		}
	}
	if failed {
		return errNotify
	}
	return nil
}

// The advisory lock covers selection and durable claims only, never network I/O.
func claimAlerts(ctx context.Context, db *pgxpool.Pool, tenant string, since time.Time) ([]alert, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,2))", tenant); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, scoredIncidents+`
 SELECT id,created,category,coalesce(reason,''),coalesce(attempt,0)+1
 FROM scored LEFT JOIN deliveries ON source=id
 WHERE created>=$2 AND ((delivery IS NULL AND severity='CRITICAL') OR
 (delivery='RETRY' AND attempt<3 AND attempted_at<=now()-CASE WHEN attempt=1 THEN interval '1 minute' ELSE interval '5 minutes' END))
 ORDER BY created,id LIMIT 10`, tenant, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []alert
	for rows.Next() {
		a := alert{Tenant: tenant, Severity: "CRITICAL"}
		if err = rows.Scan(&a.ID, &a.Created, &a.Category, &a.Reason, &a.Attempt); err != nil {
			return nil, err
		}
		batch = append(batch, a)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for _, a := range batch {
		if _, err = tx.Exec(ctx, notifyInsert, rand.Text(), tenant, a.ID, "SENDING", a.Attempt); err != nil {
			return nil, err
		}
	}
	return batch, tx.Commit(ctx)
}

func postAlert(ctx context.Context, c *http.Client, url, key string, a alert) bool {
	body, err := json.Marshal(a)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return false
	}
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", digest([]string{a.Tenant, a.ID}))
	req.Header.Set("X-Alert-Timestamp", stamp)
	req.Header.Set("X-Alert-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	res, err := c.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode >= 200 && res.StatusCode < 300
}
