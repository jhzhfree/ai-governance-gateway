package main

import (
	"bytes"
	"os"
	"testing"
)

func TestManifest(t *testing.T) {
	data, err := os.ReadFile("../../deploy/security/business-tools.example.json")
	if err != nil {
		t.Fatal(err)
	}
	b, err := generate(data)
	if err != nil || len(b.Permissions) != 2 || b.Permissions[0] != "proxy:api:orders" || b.Workflow["orders"] != "on_behalf_of" || !b.Registry.Routes[1].Mandatory {
		t.Fatal(b, err)
	}
	for from, to := range map[string]string{"on_behalf_of": "", "https://erp": "http://erp", `"search"`: `"orders"`, `"arguments"`: `"credentials"`} {
		if _, err = generate(bytes.ReplaceAll(data, []byte(from), []byte(to))); err == nil {
			t.Fatal(from)
		}
	}
}

func TestTextRoutes(t *testing.T) {
	data := []byte(`{"tenant_id":"demo","app_id":"sales","agent_id":"assistant","local_subject":"alex","spiffe_id":"spiffe://demo/assistant",
 "verify_url":"https://iam.example.org/api/v1/verify","audience":"https://gw.example.org/api/v1/security/proxy",
 "operations":[
 {"kind":"llm","alias":"chat","execution_mode":"autonomous","endpoint":"https://model.example.org/v1/chat/completions","target":"approved-model","resource":"chat","action":"read","version":"1","arguments":{}},
 {"kind":"agent","alias":"review","execution_mode":"on_behalf_of","endpoint":"https://agents.example.org/review","target":"reviewer","resource":"report","action":"write","version":"1","arguments":{}}]}`)
	b, err := generate(data)
	if err != nil || len(b.Workflow) != 0 || b.Registry.Routes[1].Caller != "assistant" || !b.Registry.Routes[0].Mandatory || b.Policy["spiffe://demo/assistant"].Tools[1].Delegates[0] != "reviewer" {
		t.Fatal(err, b)
	}
	for from, to := range map[string]string{"reviewer": "Assistant", `"write"`: `"read"`, `"read"`: `"write"`, `"arguments":{}`: `"arguments":{"x":["test"]}`} {
		if _, err = generate(bytes.ReplaceAll(data, []byte(from), []byte(to))); err == nil {
			t.Fatal(from)
		}
	}
}

func TestConnectorManifest(t *testing.T) {
	data, err := os.ReadFile("../../deploy/security/business-tools.example.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, auth := range []string{"api_key", "oauth2", "bearer", "unknown"} {
		raw := bytes.Replace(data, []byte(`"kind": "api"`), []byte(`"kind":"api","auth":"`+auth+`"`), 1)
		b, err := generate(raw)
		if auth == "unknown" {
			if err == nil {
				t.Fatal("accepted unknown auth")
			}
			continue
		}
		if err != nil || b.Registry.Routes[0].Auth != auth {
			t.Fatal(auth, err)
		}
	}
}
