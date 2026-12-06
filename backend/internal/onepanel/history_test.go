package onepanel

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWebsiteLogBounds(t *testing.T) {
	fullPage := strings.Repeat("line\n", WebsiteLogPageSize-1) + "last"
	if got, truncated := boundWebsiteLog(fullPage); got != fullPage || truncated {
		t.Fatal("a page at the line limit must be returned intact")
	}
	if got, truncated := boundWebsiteLog(fullPage + "\n"); got != fullPage+"\n" || truncated {
		t.Fatal("a 100-line page ending with a single newline must not be marked truncated")
	}
	if got, truncated := boundWebsiteLog(fullPage + "\n\n"); got != fullPage || !truncated {
		t.Fatal("a trailing extra empty line beyond the limit must be truncated")
	}
	if got, truncated := boundWebsiteLog(fullPage + "\nmore"); got != fullPage || !truncated {
		t.Fatal("extra lines must be removed and truncation reported")
	}

	prefix := strings.Repeat("x", maxWebsiteLogBytes-1)
	if got, truncated := boundWebsiteLog(prefix + "站点"); got != prefix || !truncated || !utf8.ValidString(got) {
		t.Fatal("byte limit must not split a UTF-8 rune")
	}
}

func TestClientDefaultsAndPageValidation(t *testing.T) {
	client, err := NewClient("http://127.0.0.1:9999", APIV2, "test-key", "", nil)
	if err != nil {
		t.Fatalf("NewClient with nil clock: %v", err)
	}
	if client.now == nil || client.now().IsZero() {
		t.Fatal("NewClient must default nil clock to time.Now")
	}
	for _, badPage := range []int{-1, 0, 10001} {
		if _, err := client.ListApps(t.Context(), badPage); !errors.Is(err, ErrQuery) {
			t.Fatalf("ListApps(page=%d) = %v, want ErrQuery", badPage, err)
		}
		if _, err := client.ListWebsites(t.Context(), badPage); !errors.Is(err, ErrQuery) {
			t.Fatalf("ListWebsites(page=%d) = %v, want ErrQuery", badPage, err)
		}
	}
}
