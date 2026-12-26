// guardrails serves a separate mTLS listener. No request header establishes identity.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jhzhfree/ai-governance-gateway/internal/security"
	"log"
	"net/http"
	"os"
	"time"
)

func read(key string) []byte {
	b, e := os.ReadFile(os.Getenv(key))
	if e != nil {
		log.Fatal("cannot read ", key)
	}
	return b
}
func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	dsn := os.Getenv("AIGW_DATABASE_URL")
	if dsn == "" {
		log.Fatal("AIGW_DATABASE_URL required")
	}
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		log.Fatal("database configuration invalid")
	}
	defer pool.Close()
	if len(os.Args) == 2 && os.Args[1] == "migrate" {
		if security.Install(ctx, pool) != nil {
			log.Fatal("security migration failed")
		}
		return
	}
	if _, e = pool.Exec(ctx, "SELECT a.summary,e.result FROM sec_approval a,sec_event e LIMIT 0"); e != nil {
		log.Fatal("security schema unavailable")
	}
	if len(os.Args) == 2 && os.Args[1] == "notify" {
		batch, stop := context.WithTimeout(context.Background(), 60*time.Second)
		defer stop()
		if err := security.Notify(batch, pool, os.Getenv); err != nil {
			log.Fatal(err)
		}
		return
	}
	service, e := security.New(pool, read("SEC_POLICY"))
	if e != nil {
		log.Fatal(e)
	}
	if endpoint := os.Getenv("SEC_OPA_URL"); endpoint != "" || os.Getenv("SEC_OPA_REVISION") != "" {
		if err := service.WithOPA(endpoint, os.Getenv("SEC_OPA_REVISION")); err != nil {
			log.Fatal(err)
		}
	}
	if os.Getenv("SEC_REGISTRY") != "" {
		if err := service.WithRegistry(read("SEC_REGISTRY"), os.Getenv); err != nil {
			log.Fatal(err)
		}
		if err := service.CheckProxySchema(ctx); err != nil {
			log.Fatal("proxy migration required")
		}
	}
	if len(os.Args) == 3 && os.Args[1] == "check-connector" {
		if err := service.CheckConnector(ctx, os.Args[2]); err != nil {
			log.Fatal(err)
		}
		fmt.Println("connector HEAD succeeded")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "fingerprint" {
		var change security.RouteRelease
		if json.NewDecoder(os.Stdin).Decode(&change) != nil {
			log.Fatal("invalid release")
		}
		_, hash, err := service.Candidate(change)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(hash)
		return
	}
	var handler http.Handler = service
	if dir := os.Getenv("SEC_RELEASE_DIR"); dir != "" {
		w := &watcher{dir: dir, scope: os.Getenv("SEC_RELEASE_SCOPE"), agent: os.Getenv("SEC_RELEASE_AGENT"), base: service, ready: service.CheckProxySchema}
		if w.scope == "" || w.agent == "" || os.Getenv("SEC_REGISTRY") == "" {
			log.Fatal("release scope, agent and registry required")
		}
		handler = w
		go w.run()
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(read("SEC_CLIENT_CA")) {
		log.Fatal("invalid client CA")
	}
	addr := os.Getenv("SEC_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8443"
	}
	srv := http.Server{Addr: addr, Handler: handler, ReadTimeout: 10 * time.Second, WriteTimeout: 40 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16384, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots}}
	log.Fatal(srv.ListenAndServeTLS(os.Getenv("SEC_CERT"), os.Getenv("SEC_KEY")))
}
