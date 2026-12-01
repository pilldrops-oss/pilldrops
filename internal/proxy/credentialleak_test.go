package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pilldrops-oss/pilldrops/internal/auth/previewtoken"
)

// browserTok is a real browser credential, the only thing the gate reads from ?token=.
var browserTok = previewtoken.BrowserAt([]byte("k"), "sb-1", 8000, "org", time.Unix(1900000000, 0))

type fixedResolver string

func (f fixedResolver) PreviewTarget(context.Context, string, int, string) (string, error) {
	return string(f), nil
}

// The tokens the preview gate reads must not reach the customer's application,
// where they land in its access log and anything else it records.
//
// Against the old code this fails on the first assertion: the whole query was
// forwarded verbatim, credential values included.
func TestPreviewCredentialsAreStrippedBeforeTheApp(t *testing.T) {
	var gotQuery string
	app := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
	}))
	defer app.Close()

	h := Handler(fixedResolver(strings.TrimPrefix(app.URL, "http://")))
	req := httptest.NewRequest("GET",
		"/preview/sb-1/8000/app?token="+browserTok+"&ptok=hop-secret&page=2", nil)
	req = requestWithPreviewOrg(req, "default")
	h(httptest.NewRecorder(), req)

	for _, leaked := range []string{browserTok, "hop-secret", "token=", "ptok="} {
		if strings.Contains(gotQuery, leaked) {
			t.Errorf("the app was sent %q in %q", leaked, gotQuery)
		}
	}
	if !strings.Contains(gotQuery, "page=2") {
		t.Errorf("the app's own query parameters were dropped: %q", gotQuery)
	}
}

func TestOnlyThePreviewCredentialsAreDropped(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"a=1&b=2", "a=1&b=2"},
		{"token=" + browserTok, ""},
		{"ptok=x", ""},
		{"a=1&ptok=x&token=" + browserTok, "a=1"},
		// The application's own token is not a preview credential and reaches it
		// untouched: Vite's HMR socket sends ?token=<12 chars>, reset links their own.
		{"token=x", "token=x"},
		{"token=Xy3_9kQ-aB0z", "token=Xy3_9kQ-aB0z"},
		{"z=1&token=reset-abc123", "z=1&token=reset-abc123"},
		{"token=reset-abc&token=" + browserTok, "token=reset-abc"},
		{"ptok=x&token=reset-abc", "token=reset-abc"},
		// A name that merely contains one of them stays: an app may well have
		// its own ?token_hint=.
		{"token_hint=1", "token_hint=1"},
		// Unparseable and still carrying a token: the app gets nothing rather
		// than a credential. A query with no "tok" in it anywhere cannot be
		// carrying either name, so it is passed through untouched.
		{"%zz&token=" + browserTok, ""},
		{"%zz", "%zz"},
	} {
		if got := withoutPreviewCredentials(tc.in); got != tc.want {
			t.Errorf("withoutPreviewCredentials(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
