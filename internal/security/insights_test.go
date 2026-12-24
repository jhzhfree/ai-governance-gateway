package security

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/jhzhfree/ai-governance-gateway/internal/testutil"
)

func TestPreviewWindowAndIsolation(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	ctx := t.Context()
	if err := Install(ctx, db); err != nil {
		t.Fatal(err)
	}
	const scope = "proxy:llm:chat"
	admin := Principal{Reviewer: true, RouteAdmin: true, Tenant: "t", Subject: "admin"}
	worker := Principal{Tenant: "t", Application: "app", Tools: []Tool{{ID: scope}}}
	s := Service{db: db, policy: "policy", identities: map[string]Principal{"worker": worker}, registry: &Registry{Application: "app", Routes: []Route{{Alias: "chat", Kind: "llm"}}}}
	type result struct {
		Samples   int
		Hits      int `json:"candidate_hits"`
		Truncated bool
	}
	preview := func() result {
		t.Helper()
		body := bytes.NewBufferString(`{"scope":"proxy:llm:chat","revision":0,"policy_version":"policy","input_limit":8}`)
		w := httptest.NewRecorder()
		s.preview(ctx, w, httptest.NewRequest("POST", "/", body), admin)
		var stats result
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &stats) != nil {
			t.Fatal(w.Code, w.Body)
		}
		return stats
	}
	_, err := db.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result,created)
 SELECT id,tenant,'actor','agent',stage,jsonb_build_object('evidence',jsonb_build_object('application_id',app,'input_bytes',99)),stamp
 FROM (VALUES ('old','t','app','proxy:llm:chat',now()-interval '169 hours'),
 ('app','t','another','proxy:llm:chat',now()),('tenant','other','app','proxy:llm:chat',now()),
 ('stage','t','app','proxy:llm:chat/result',now())) AS x(id,tenant,app,stage,stamp);
 INSERT INTO sec_event(id,tenant,actor,agent,stage,result) VALUES ('legacy','t','actor','agent','proxy:llm:chat','{}')`)
	if err != nil {
		t.Fatal(err)
	}
	if got := preview(); got != (result{}) {
		t.Fatal(got)
	}
	_, err = db.Exec(ctx, `INSERT INTO sec_event(id,tenant,actor,agent,stage,result,created)
 SELECT n::text,'t','actor','agent','proxy:llm:chat',jsonb_build_object('evidence',jsonb_build_object('application_id','app','input_bytes',CASE WHEN n IN (1,10001) THEN 9 ELSE 8 END)),now()-n*interval '1 second'
 FROM generate_series(1,10001) n`)
	if err != nil {
		t.Fatal(err)
	}
	if got := preview(); got.Samples != 10000 || !got.Truncated || got.Hits != 1 {
		t.Fatal(got)
	}
	var controls, events int
	if err := db.QueryRow(ctx, "SELECT (SELECT count(*) FROM sec_route_control),(SELECT count(*) FROM sec_event)").Scan(&controls, &events); err != nil || controls != 0 || events != 10006 {
		t.Fatal(controls, events, err)
	}
}

func TestTrendUTCWindow(t *testing.T) {
	db := testutil.EmptyDatabase(t)
	ctx := t.Context()
	if err := Install(ctx, db); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	// A non-UTC session must not shift the first or last partial day.
	_, err = tx.Exec(ctx, `SET LOCAL TIME ZONE 'Asia/Shanghai';
 WITH boundary AS (SELECT date_trunc('day',now(),'UTC') AS today)
 INSERT INTO sec_event(id,tenant,actor,agent,stage,result,created)
 SELECT id,'t','actor','agent','detect/input',jsonb_build_object('decision',decision,'reason',reason),stamp
 FROM boundary CROSS JOIN LATERAL (VALUES
 ('before','BLOCK','SECRET',today-interval '144 hours 1 second'),
 ('first','BLOCK','PII',today-interval '144 hours'),
 ('second','BLOCK','SECRET',today-interval '144 hours'),
 ('end','BLOCK','INJECTION',now()),
 ('approval','APPROVAL','TOOL_POLICY',now()),
 ('future','BLOCK','ROUTE_INPUT_LIMIT',now()+interval '1 hour')) AS x(id,decision,reason,stamp)`)
	if err != nil {
		t.Fatal(err)
	}
	var days []struct{ Total, Blocked, Approvals, Sensitive, Injections, Oversized int }
	if err := tx.QueryRow(ctx, trendSQL, "t").Scan(&days); err != nil {
		t.Fatal(err)
	}
	if len(days) != 7 || days[0].Total != 2 || days[0].Sensitive != 2 || days[6].Total != 2 || days[6].Blocked != 1 || days[6].Injections != 1 || days[6].Approvals != 1 || days[6].Oversized != 0 {
		t.Fatal(days)
	}
	for _, day := range days[1:6] {
		if day.Total != 0 {
			t.Fatal(days)
		}
	}
}
