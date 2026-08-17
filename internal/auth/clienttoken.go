package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/simone-vibes/vibez/internal/config"
)

const (
	webPageURLTemplate  = "https://music.apple.com/%s/search"
	clientStorefrontURL = "https://amp-api.music.apple.com/v1/me/storefront"
	defaultStorefront   = "us"
	webUserAgent        = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
)

// ClientTokenStatus is shown when the saved media-user-token is rejected.
const ClientTokenStatus = "Apple Music client token rejected - sign in again"

// ClientTokenMode reports whether the config uses the unofficial Apple Music
// web session instead of the official MusicKit user-token flow.
func ClientTokenMode(cfg *config.Config) bool {
	return cfg != nil && cfg.AppleMediaUserToken != ""
}

// HasUserToken reports whether either supported Apple Music credential exists.
func HasUserToken(cfg *config.Config) bool {
	return cfg != nil && (cfg.AppleUserToken != "" || cfg.AppleMediaUserToken != "")
}

// Prepare resolves the public web access token and maps the media cookie into
// the MusicKit player token slot. The web access token is intentionally kept in
// memory; Apple rotates it in the music.apple.com JavaScript bundle.
func Prepare(cfg *config.Config) error {
	ApplyEmbedded(cfg)
	if !ClientTokenMode(cfg) {
		return nil
	}

	webToken, err := DiscoverWebToken(context.Background(), cfg.StoreFront)
	if err != nil {
		return fmt.Errorf("discovering Apple Music web token: %w", err)
	}
	cfg.AppleDeveloperToken = webToken
	cfg.AppleUserToken = cfg.AppleMediaUserToken
	return nil
}

// DiscoverWebToken obtains the public access token shipped in the Apple Music
// web application's JavaScript bundle. This follows the same runtime flow used
// by unofficial clients such as Orpheus and OnTheSpot: the page supplies the
// access token, while the user's media-user-token cookie supplies account
// authorization.
func DiscoverWebToken(ctx context.Context, storefront string) (string, error) {
	if storefront == "" {
		storefront = defaultStorefront
	}
	storefront = strings.ToLower(storefront)

	pageURL, err := url.Parse(fmt.Sprintf(webPageURLTemplate, url.PathEscape(storefront)))
	if err != nil {
		return "", fmt.Errorf("invalid storefront: %w", err)
	}
	return discoverWebToken(ctx, pageURL, &http.Client{Timeout: 15 * time.Second})
}

func discoverWebToken(ctx context.Context, pageURL *url.URL, client *http.Client) (string, error) {
	page, err := fetchWebResource(ctx, pageURL.String(), client)
	if err != nil {
		return "", fmt.Errorf("loading Apple Music page: %w", err)
	}

	scripts, err := scriptURLs(pageURL, page)
	if err != nil {
		return "", err
	}
	for _, scriptURL := range scripts {
		script, fetchErr := fetchWebResource(ctx, scriptURL, client)
		if fetchErr != nil {
			continue
		}
		if token, tokenErr := extractWebToken(script); tokenErr == nil {
			return token, nil
		}
	}
	return "", fmt.Errorf("Apple Music page did not expose a web access token")
}

func fetchWebResource(ctx context.Context, resourceURL string, client *http.Client) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, resourceURL, nil) //nolint:gosec // URL is a fixed Apple Music endpoint or test server
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/html,application/javascript")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("User-Agent", webUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("unexpected HTTP status %s", resp.Status)
	}

	const maxWebResourceSize = 16 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxWebResourceSize))
	if err != nil {
		return nil, err
	}
	return body, nil
}

func scriptURLs(pageURL *url.URL, page []byte) ([]string, error) {
	scriptRE, err := regexp.Compile(`(?i)<script[^>]+src=["']([^"']+\.js(?:\?[^"']*)?)["']`)
	if err != nil {
		return nil, fmt.Errorf("compiling Apple Music script matcher: %w", err)
	}

	matches := scriptRE.FindAllSubmatch(page, -1)
	if len(matches) == 0 {
		return nil, fmt.Errorf("Apple Music page did not expose a JavaScript bundle")
	}

	urls := make([]string, 0, len(matches))
	for _, match := range matches {
		ref, parseErr := url.Parse(string(match[1]))
		if parseErr != nil {
			continue
		}
		resolved := pageURL.ResolveReference(ref)
		if resolved.Scheme != "https" || resolved.Host != pageURL.Host {
			continue
		}
		urls = append(urls, resolved.String())
	}
	if len(urls) == 0 {
		return nil, fmt.Errorf("Apple Music page exposed no usable JavaScript bundle")
	}
	return urls, nil
}

func extractWebToken(script []byte) (string, error) {
	jwtRE, err := regexp.Compile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
	if err != nil {
		return "", fmt.Errorf("compiling Apple Music token matcher: %w", err)
	}

	for _, candidate := range jwtRE.FindAll(script, -1) {
		parts := strings.Split(string(candidate), ".")
		if len(parts) != 3 {
			continue
		}
		payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
		if decodeErr != nil {
			continue
		}
		var claims struct {
			Issuer string `json:"iss"`
		}
		if json.Unmarshal(payload, &claims) != nil {
			continue
		}
		if claims.Issuer == "AMPWebPlay" {
			return string(candidate), nil
		}
	}
	return "", fmt.Errorf("Apple Music bundle did not contain an AMPWebPlay token")
}

// CheckClientToken validates the saved media cookie against the Apple Music
// web API. A network failure is treated as inconclusive so an outage never
// destroys a user's locally saved credential.
func CheckClientToken(devToken, clientToken string) TokenStatus {
	return checkClientToken(clientStorefrontURL, devToken, clientToken)
}

func checkClientToken(endpoint, devToken, clientToken string) TokenStatus {
	if devToken == "" {
		return DeveloperTokenRejected
	}
	if clientToken == "" {
		return ClientTokenRejected
	}

	switch probeWithHeader(endpoint, devToken, clientToken, "Media-User-Token") {
	case probeRejected:
		return ClientTokenRejected
	case probeAccepted, probeInconclusive:
		return TokensValid
	default:
		return TokensValid
	}
}
