package onepanel

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWebsiteLogBounds(t *testing.T) {
	fullPage := strings.Repeat("line\n", WebsiteLogPageSize-1) + "last"
	if got, truncated := boundWebsiteLog(fullPage); got != fullPage || truncated {
		t.Fatal("a page at the line limit must be returned intact")
	}
	if got, truncated := boundWebsiteLog(fullPage + "\nmore"); got != fullPage || !truncated {
		t.Fatal("extra lines must be removed and truncation reported")
	}

	prefix := strings.Repeat("x", maxWebsiteLogBytes-1)
	if got, truncated := boundWebsiteLog(prefix + "站点"); got != prefix || !truncated || !utf8.ValidString(got) {
		t.Fatal("byte limit must not split a UTF-8 rune")
	}
}
