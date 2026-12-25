package openapi_test

import (
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// The pinned kin-openapi validator supports 3.0, which predates mutualTLS.
// Check the security requirement and operation coverage here. Validate the
// full 3.1 schema separately with openapi-spec-validator.
func TestSecurityContract(t *testing.T) {
	doc, err := openapi3.NewLoader().LoadFromFile("security.json")
	if err != nil {
		t.Fatal(err)
	}
	if doc.OpenAPI != "3.1.0" || len(doc.Security) != 1 || doc.Components.SecuritySchemes["mtls"].Value.Type != "mutualTLS" {
		t.Fatal("expected mutual TLS")
	}
	if _, ok := doc.Security[0]["mtls"]; !ok {
		t.Fatal("missing client certificate requirement")
	}
	if trace := doc.Paths.Find("/audit/traces/{decision_id}"); trace == nil || trace.Get == nil || trace.Get.Security != nil || len(trace.Get.Parameters) != 1 {
		t.Fatal("missing reviewer trace")
	}
	if item := doc.Paths.Find("/audit/incidents"); item == nil || item.Get == nil || item.Get.Security != nil {
		t.Fatal("missing reviewer incidents")
	}
	for _, path := range []string{"/iam/revocation", "/audit/incidents/link", "/audit/incidents/rule", "/audit/incidents/response", "/detect/input", "/detect/output", "/mcp/authorize", "/execution-grants/redeem", "/rag/check"} {
		item := doc.Paths.Find(path)
		if item == nil || item.Post == nil || item.Post.Security != nil || item.Post.RequestBody == nil {
			t.Fatalf("invalid contract for %s", path)
		}
	}
}
