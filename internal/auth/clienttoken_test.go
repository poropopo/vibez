package auth

import (
	"context"
	"encoding/base64"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/simone-vibes/vibez/internal/config"
)

func testJWT(issuer string) string {
	encode := func(value string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(value))
	}
	return encode(`{"alg":"ES256"}`) + "." + encode(fmt.Sprintf(`{"iss":%q}`, issuer)) + ".signature"
}

func TestExtractWebToken_SelectsAMPWebPlay(t *testing.T) {
	wanted := testJWT("AMPWebPlay")
	script := []byte(`const other = "` + testJWT("other") + `"; const web = "` + wanted + `";`)

	got, err := extractWebToken(script)
	if err != nil {
		t.Fatalf("extractWebToken: %v", err)
	}
	if got != wanted {
		t.Fatalf("token = %q, want AMPWebPlay token", got)
	}
}

func TestDiscoverWebToken_LoadsPageBundle(t *testing.T) {
	wanted := testJWT("AMPWebPlay")
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/us/search":
			_, _ = fmt.Fprint(w, `<script type="module" src="/assets/index-test.js"></script>`)
		case "/assets/index-test.js":
			_, _ = fmt.Fprint(w, `const accessToken = "`+wanted+`";`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pageURL, err := url.Parse(srv.URL + "/us/search")
	if err != nil {
		t.Fatal(err)
	}
	got, err := discoverWebToken(context.Background(), pageURL, srv.Client())
	if err != nil {
		t.Fatalf("discoverWebToken: %v", err)
	}
	if got != wanted {
		t.Fatalf("token = %q, want discovered token", got)
	}
}

func TestCheckClientToken_SendsMediaHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer web-token" {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.Header.Get("Media-User-Token") != "media-token" {
			t.Errorf("Media-User-Token = %q", r.Header.Get("Media-User-Token"))
		}
		if r.Header.Get("Music-User-Token") != "" {
			t.Errorf("Music-User-Token = %q, want unset", r.Header.Get("Music-User-Token"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if got := checkClientToken(srv.URL, "web-token", "media-token"); got != TokensValid {
		t.Fatalf("checkClientToken = %v, want TokensValid", got)
	}
}

func TestCheckClientToken_RejectsExpiredCookie(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	if got := checkClientToken(srv.URL, "web-token", "media-token"); got != ClientTokenRejected {
		t.Fatalf("checkClientToken = %v, want ClientTokenRejected", got)
	}
}

func TestClientTokenMux_AcceptsToken(t *testing.T) {
	tmpl, err := template.New("client-login").Parse(`<html>client</html>`)
	if err != nil {
		t.Fatal(err)
	}
	tokenCh := make(chan string, 1)
	errCh := make(chan error, 1)
	mux := buildClientTokenMux(tmpl, tokenCh, errCh)

	req := httptest.NewRequest(http.MethodPost, "/callback", strings.NewReader(`{"client_token":"media-token"}`))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	mux.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", resp.Code, http.StatusOK)
	}
	if got := <-tokenCh; got != "media-token" {
		t.Fatalf("token = %q, want media-token", got)
	}
	select {
	case err := <-errCh:
		t.Fatalf("unexpected auth error: %v", err)
	default:
	}
}

func TestLogout_ClearsClientToken(t *testing.T) {
	path := t.TempDir() + "/config.json"
	cfg := &config.Config{
		AppleUserToken:      "music-user-token",
		AppleMediaUserToken: "media-token",
		StoreFront:          "us",
		AuthPort:            7777,
	}
	if err := cfg.Save(path); err != nil {
		t.Fatal(err)
	}

	if err := Logout(cfg); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if cfg.AppleUserToken != "" || cfg.AppleMediaUserToken != "" {
		t.Fatalf("tokens after logout: user=%q media=%q", cfg.AppleUserToken, cfg.AppleMediaUserToken)
	}
}
