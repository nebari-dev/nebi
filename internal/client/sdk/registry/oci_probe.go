package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const probeManifestPath = "/v2/nebi-probe-zz9/nope-zz9/manifests/latest"

func hasOCIChallenge(headers []string) bool {
	for _, h := range headers {
		lower := strings.ToLower(strings.TrimSpace(h))
		if lower == "basic" || strings.HasPrefix(lower, "basic ") {
			return true
		}
		if strings.HasPrefix(lower, "bearer ") && strings.Contains(lower, "realm=") {
			return true
		}
	}
	return false
}

func isOCIErrorBody(body []byte) bool {
	var env struct {
		Errors []struct {
			Code string `json:"code"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return false
	}
	return len(env.Errors) > 0 && env.Errors[0].Code != ""
}

func (b *ociRegistry) probeMissingManifest(ctx context.Context, target *url.URL) error {
	scheme, host := "https", b.apiHost()
	if b.plainHTTP {
		scheme = "http"
	}
	if target != nil && target.Host != "" {
		scheme, host = target.Scheme, target.Host
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s://%s%s", scheme, host, probeManifestPath), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", ocispec.MediaTypeImageManifest)
	resp, err := b.client.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if readErr == nil && isOCIErrorBody(body) {
			return nil
		}
	}
	return fmt.Errorf("%w: the host did not answer as an OCI registry", ErrUnreachable)
}

func isOCIManifestMediaType(mt string) bool {
	if base, _, ok := strings.Cut(mt, ";"); ok {
		mt = strings.TrimSpace(base)
	}
	switch mt {
	case ocispec.MediaTypeImageManifest,
		ocispec.MediaTypeImageIndex,
		"application/vnd.oci.artifact.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.v2+json",
		"application/vnd.docker.distribution.manifest.list.v2+json",
		"application/vnd.docker.distribution.manifest.v1+json",
		"application/vnd.docker.distribution.manifest.v1+prettyjws":
		return true
	default:
		return false
	}
}
