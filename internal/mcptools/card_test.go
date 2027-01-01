package mcptools

import (
	"strings"
	"testing"
)

func TestApprovalTextFitsAndKeepsBothEnds(t *testing.T) {
	if short := "tool\n{}"; fitCard(short) != short {
		t.Fatal("short text must not change")
	}
	got := fitCard("START\n" + strings.Repeat("x", 5000) + "\nTAILMARKER")
	if !strings.HasPrefix(got, "WARNING: too long to show.") || !strings.Contains(got, "START") || !strings.HasSuffix(got, "TAILMARKER") {
		t.Fatalf("card text = %q", got)
	}
	if rows := strings.Count(got, "\n") + 1; rows > cardRows {
		t.Fatalf("rows = %d, want at most %d", rows, cardRows)
	}
}

func TestApprovalTextWarnsForWideCharacters(t *testing.T) {
	got := fitCard("{\"path\": \"" + strings.Repeat("漢", 1050) + "\",\n\"zzz\": \"TAILMARKER\"}")
	if !strings.HasPrefix(got, "WARNING") || !strings.Contains(got, "TAILMARKER") {
		t.Fatalf("card text = %q", got)
	}
}
