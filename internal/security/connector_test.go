package security

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestConnectorRotation(t *testing.T) {
	file := t.TempDir() + "/credential"
	set := func(v string) {
		if err := os.WriteFile(file, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set("first")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/token" {
			id, key, ok := q.BasicAuth()
			if !ok || id != "client" || key != "second" || q.FormValue("grant_type") != "client_credentials" {
				w.WriteHeader(401)
				return
			}
			w.Write([]byte(`{"access_token":"access","token_type":"Bearer"}`))
			return
		}
		auth := q.Header.Get("Authorization")
		key := q.Header.Get("X-API-Key")
		if q.Method != "HEAD" || !((key == "first" && auth == "") || (key == "" && (auth == "Bearer access" || auth == "Bearer second"))) {
			w.WriteHeader(401)
		}
	}))
	defer server.Close()
	s := &Service{registry: &Registry{client: server.Client()}}
	env := map[string]string{"SEC_UPSTREAM_x_FILE": file, "SEC_UPSTREAM_x_TOKEN_URL": server.URL + "/token", "SEC_UPSTREAM_x_CLIENT_ID": "client"}
	load := func(auth string) {
		r := Route{Kind: "api", Auth: auth, Alias: "x", TokenEnv: "SEC_UPSTREAM_x", Mandatory: true, Endpoint: server.URL}
		if !r.configureConnector(func(k string) string { return env[k] }) {
			t.Fatal(auth)
		}
		s.registry.Routes = []Route{r}
	}
	check := func(want bool) {
		if (s.CheckConnector(context.Background(), "x") == nil) != want {
			t.Fatal("check", want)
		}
	}
	load("api_key")
	check(true)
	set("second")
	check(false)
	load("bearer")
	check(true)
	load("oauth2")
	check(true)
	set("wrong")
	check(false)
	set("")
	check(false)
}

func TestConnectorDispatch(t *testing.T) {
	calls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.Method != "POST" || q.Header.Get("X-API-Key") != "rotated" || q.Header.Get("Authorization") != "" ||
			q.Header.Get("Idempotency-Key") != "decision" || q.Header.Get("X-Execution-Mode") != "autonomous" {
			w.WriteHeader(401)
			return
		}
		calls++
		w.Write([]byte(`{"output":"accepted"}`))
	}))
	defer server.Close()
	file := t.TempDir() + "/key"
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	r := Route{Kind: "api", Alias: "orders", Mode: "autonomous", Auth: "api_key", Endpoint: server.URL,
		Mandatory: true, TokenEnv: "SEC_UPSTREAM_orders"}
	if !r.configureConnector(func(string) string { return file }) {
		t.Fatal("configuration")
	}
	registry := Registry{client: server.Client()}
	if _, ok := registry.send(context.Background(), r, Request{}, "decision"); ok {
		t.Fatal("invalid credential")
	}
	if err := os.WriteFile(file+".new", []byte("rotated"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(file+".new", file); err != nil {
		t.Fatal(err)
	}
	if out, ok := registry.send(context.Background(), r, Request{}, "decision"); !ok || out != "accepted" {
		t.Fatal("dispatch")
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, ok := registry.send(context.Background(), r, Request{}, "decision"); ok {
		t.Fatal("public key file")
	}
	server.Close()
	if calls != 1 {
		t.Fatal("unexpected dispatch count", calls)
	}
}
