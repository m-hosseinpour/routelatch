package update

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func TestSanitizeTextNeutralizesControlAndBidi(t *testing.T) {
	input := "ok\x1b[31m\u202eevil\u2066\nnext"
	got := sanitizeText(input)
	if strings.ContainsAny(got, "\x1b\u202e\u2066\n") {
		t.Fatalf("sanitizeText(%q) = %q, still contains control or bidi characters", input, got)
	}
	long := sanitizeText(strings.Repeat("a", 500))
	if len([]rune(long)) > 124 {
		t.Errorf("sanitizeText did not bound output: %d runes", len([]rune(long)))
	}
}

func TestSanitizeOriginDropsPathAndQuery(t *testing.T) {
	u, err := url.Parse("https://api.github.com/repos/owner/repo?access_token=secret")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got := sanitizeOrigin(u); got != "https://api.github.com" {
		t.Errorf("sanitizeOrigin = %q, want only the origin", got)
	}
}

func TestUnwrapURLErrorDropsSignedURL(t *testing.T) {
	wrapped := &url.Error{
		Op:  "Get",
		URL: "https://release-assets.githubusercontent.com/asset?signature=secret",
		Err: errors.New("redirect refused"),
	}
	got := unwrapURLError(wrapped)
	if strings.Contains(got.Error(), "signature") || strings.Contains(got.Error(), "release-assets") {
		t.Fatalf("unwrapURLError = %q, still embeds the request URL", got)
	}
}

func TestMemberErrorsDoNotEchoRawControls(t *testing.T) {
	err := validateMemberName("bad\u202e/../x", false)
	if err == nil {
		t.Fatal("validateMemberName accepted an unsafe name")
	}
	if strings.ContainsRune(err.Error(), '\u202e') {
		t.Fatalf("error %q echoes a bidi control", err)
	}
}
