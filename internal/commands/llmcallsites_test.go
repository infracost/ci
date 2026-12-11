package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/infracost/go-proto/pkg/tree/ai/code"
	"github.com/infracost/vcs/pkg/vcs/comment"
)

func writeCheckoutFile(t *testing.T, dir, path, content string) {
	t.Helper()
	full := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func llmSite(index, line int, model string) comment.LLMCallSite {
	return comment.LLMCallSite{ProjectName: "app", CallSite: code.CallSite{
		Address:   fmt.Sprintf(`model_call["app/llm.ts"]["run"]["messages.create"][%d]`, index),
		Filename:  "app/llm.ts",
		StartLine: int64(line),
		SDK:       "anthropic",
		Operation: "messages.create",
		Model:     model,
		Resolved:  true,
	}}
}

// A call inserted above another of the same operation shifts the other's
// index. With the diff, the comment lists only the inserted call.
func TestLLMCallSiteChangedLinesInsertedAbove(t *testing.T) {
	base, head := t.TempDir(), t.TempDir()
	writeCheckoutFile(t, base, "app/llm.ts", "create('claude-haiku-4-5')\ncreate('claude-sonnet-4-5')\n")
	writeCheckoutFile(t, head, "app/llm.ts", "create('claude-sonnet-4')\ncreate('claude-haiku-4-5')\ncreate('claude-sonnet-4-5')\n")

	data := comment.Data{
		LLMCallSites: []comment.LLMCallSite{
			llmSite(0, 1, "claude-sonnet-4"),
			llmSite(1, 2, "claude-haiku-4-5"),
			llmSite(2, 3, "claude-sonnet-4-5"),
		},
		PreviousLLMCallSites: []comment.LLMCallSite{
			llmSite(0, 1, "claude-haiku-4-5"),
			llmSite(1, 2, "claude-sonnet-4-5"),
		},
	}

	render := func(t *testing.T) string {
		t.Helper()
		body, err := comment.Render(comment.FlatTemplate, 65536, comment.SizeUnitRunes, nil, data)
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		return body
	}

	// By address alone, all three calls look added or changed.
	if body := render(t); !strings.Contains(body, "adds or changes 3 LLM call sites") {
		t.Fatalf("without the diff, want 3 call sites listed:\n%s", body)
	}

	data.ChangedLine = llmCallSiteChangedLines(context.Background(), base, head, data)
	if data.ChangedLine == nil {
		t.Fatal("ChangedLine is nil")
	}
	if body := render(t); !strings.Contains(body, "adds or changes 1 LLM call site") {
		t.Errorf("with the diff, want only the inserted call site listed:\n%s", body)
	}
}

func TestLLMCallSiteChangedLinesSameCallSites(t *testing.T) {
	sites := []comment.LLMCallSite{llmSite(0, 1, "claude-haiku-4-5")}
	data := comment.Data{LLMCallSites: sites, PreviousLLMCallSites: sites}
	if llmCallSiteChangedLines(context.Background(), t.TempDir(), t.TempDir(), data) != nil {
		t.Error("ChangedLine is set when both sides have the same call sites")
	}
}
