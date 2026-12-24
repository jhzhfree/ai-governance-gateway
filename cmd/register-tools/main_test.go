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
