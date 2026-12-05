package app

import (
	"context"
	"testing"

	"subfusion/internal/routing"
)

// minimalNativeRouting is the minimal native routing the create flow seeds: one
// select group and the terminal MATCH rule. The production parser must accept it
// so a newly created routing opens and compiles.
const minimalNativeRouting = `version: 1
groups:
  - name: Proxy
    type: select
    members:
      - all: true
rules:
  - "MATCH,Proxy"
`

// TestCreateRoutingAcceptsMinimalNativeTemplate pins the create contract: a
// direct model is validated through the production parser before storage and the
// stored model round-trips through routing.Parse.
func TestCreateRoutingAcceptsMinimalNativeTemplate(t *testing.T) {
	env := newTestEnv(t)
	env.service.RoutingParser = NewRoutingParser()

	created, err := env.service.CreateRouting(context.Background(), RoutingCreateInput{
		Name:  "最小路由",
		Model: minimalNativeRouting,
	})
	if err != nil {
		t.Fatalf("CreateRouting with minimal template: %v", err)
	}
	if created.ID == "" {
		t.Fatal("CreateRouting returned an empty id")
	}
	if created.Name != "最小路由" {
		t.Fatalf("created name = %q, want %q", created.Name, "最小路由")
	}
	if created.Counts.Groups != 1 || created.Counts.Rules != 1 {
		t.Fatalf("counts = %+v, want 1 group and 1 rule", created.Counts)
	}
	parsed, err := routing.Parse([]byte(created.Model))
	if err != nil {
		t.Fatalf("routing.Parse(created model): %v", err)
	}
	if len(parsed.Groups) != 1 || parsed.Groups[0].Name != "Proxy" {
		t.Fatalf("groups = %+v, want the seeded Proxy group", parsed.Groups)
	}
	if len(parsed.Rules) != 1 || !parsed.Rules[0].IsMatch() {
		t.Fatalf("rules = %v, want one terminal MATCH rule", parsed.Rules)
	}
}
