package guardrails

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"github.com/jhzhfree/ai-governance-gateway/internal/security"
	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
	"math/big"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestExecute(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	if e := security.Install(t.Context(), db); e != nil {
		t.Fatal(e)
	}
	cfg, e := os.ReadFile("../../deploy/security/policy.json")
	if e != nil {
		t.Fatal(e)
	}
	s, e := security.New(db, cfg)
	if e != nil {
		t.Fatal(e)
	}
	srv := httptest.NewUnstartedServer(s)
	ca, cert := testCertificates(t)
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca}
	srv.StartTLS()
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	c, e := New(srv.URL, cert, roots)
	if e != nil {
		t.Fatal(e)
	}
	n := 0
	run := func(context.Context, Call) (string, error) { n++; return "api_key=confidential", nil }
	q := Call{Execution: "one", Tool: "unknown", Action: "read", Resource: "kb:public", Version: "1", Args: map[string]string{"scope": "public"}}
	if _, _, err := c.Execute(t.Context(), q, run); !errors.Is(err, ErrBlocked) || n != 0 {
		t.Fatal("unknown tool", err)
	}
	q.Tool = "kb.search"
	if result, _, err := c.Execute(t.Context(), q, run); !errors.Is(err, ErrWithheld) || result != "" || n != 1 {
		t.Fatal("result leaked", err)
	}
	q = Call{Execution: "two", Tool: "ticket.update", Action: "write", Resource: "ticket:42", Version: "1", Args: map[string]string{"status": "open"}}
	if _, d, err := c.Execute(t.Context(), q, run); !errors.Is(err, ErrPending) || n != 1 || d.Approval == "" {
		t.Fatal("unapproved write", err)
	}
}
func testCertificates(t *testing.T) (*x509.CertPool, tls.Certificate) {
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	uri, _ := url.Parse("spiffe://demo.local/analyst")
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), URIs: []*url.URL{uri}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(leaf)
	return roots, tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
