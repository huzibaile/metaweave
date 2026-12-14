// Package seeding 测试包内工作流种子行为。
package seeding

import (
	"testing"

	domainwf "github.com/huzibaile/metaweave/internal/domain/workflow"
)

func TestDefinitionContentEqualIgnoresIdentityAndTimestamps(t *testing.T) {
	a := domainwf.Definition{
		ID: "wf-1", ResourceID: "res-1", LogicalID: "article", Version: 1,
		Name: "审批", InitialState: "draft",
		States:      []domainwf.State{{Code: "draft", Name: "草稿"}, {Code: "done", Name: "完成", Final: true}},
		Transitions: []domainwf.Transition{{Action: "submit", From: "draft", To: "done", Permission: "p"}},
	}
	b := a
	b.ID = "wf-2"
	b.Version = 2
	if !definitionContentEqual(a, b) {
		t.Fatal("identity or version change must not create a new version")
	}
	b.Transitions = []domainwf.Transition{{Action: "submit", From: "draft", To: "draft"}}
	if definitionContentEqual(a, b) {
		t.Fatal("changed transition must create a new version")
	}
}
