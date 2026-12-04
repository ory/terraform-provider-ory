package action

import (
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
)

// storedBodyURL returns the object storage URL the Ory API reports for body.
func storedBodyURL(body string) string {
	sum := sha512.Sum512([]byte(body))
	return "https://storage.googleapis.com/bucket/" + hex.EncodeToString(sum[:]) + ".jsonnet"
}

// TestReadBody covers how readBody maps the body the API reports to state:
// a stored body is downloaded only on import or when its hash no longer
// matches state, and a configuration without a body never reads one outside
// an import. Regression for issue #483.
func TestReadBody(t *testing.T) {
	const (
		body    = "function(ctx) {\n  identity_id: ctx.identity.id,\n}\n"
		changed = "function(ctx) {\n  changed_in_console: true,\n}\n"
	)
	padded := "base64://" + base64.StdEncoding.EncodeToString([]byte(body))
	unpadded := "base64://" + base64.RawStdEncoding.EncodeToString([]byte(body))
	errDownload := errors.New("connection reset")

	tests := []struct {
		name      string
		apiBody   string
		prior     types.String
		importing bool
		// download is what the stubbed download returns. A nil download fails
		// the test if readBody downloads.
		download func() ([]byte, error)
		want     types.String
	}{
		{
			name:    "a configuration without a body does not read the stored body",
			apiBody: storedBodyURL(body),
			prior:   types.StringNull(),
			want:    types.StringNull(),
		},
		{
			name:      "an import downloads the stored body",
			apiBody:   storedBodyURL(body),
			prior:     types.StringNull(),
			importing: true,
			download:  func() ([]byte, error) { return []byte(body), nil },
			want:      types.StringValue(body),
		},
		{
			name:      "an import of a hook without a body keeps null",
			apiBody:   "",
			prior:     types.StringNull(),
			importing: true,
			want:      types.StringNull(),
		},
		{
			name:    "a matching hash keeps the state value without a download",
			apiBody: storedBodyURL(body),
			prior:   types.StringValue(body),
			want:    types.StringValue(body),
		},
		{
			name:    "a matching hash keeps a padded base64 state value",
			apiBody: storedBodyURL(body),
			prior:   types.StringValue(padded),
			want:    types.StringValue(padded),
		},
		{
			name:    "a matching hash keeps an unpadded base64 state value",
			apiBody: storedBodyURL(body),
			prior:   types.StringValue(unpadded),
			want:    types.StringValue(unpadded),
		},
		{
			name:     "a body changed outside Terraform is downloaded",
			apiBody:  storedBodyURL(changed),
			prior:    types.StringValue(body),
			download: func() ([]byte, error) { return []byte(changed), nil },
			want:     types.StringValue(changed),
		},
		{
			name:    "a body removed outside Terraform clears state",
			apiBody: "",
			prior:   types.StringValue(body),
			want:    types.StringNull(),
		},
		{
			name:    "an empty configured body stays empty",
			apiBody: "",
			prior:   types.StringValue(""),
			want:    types.StringValue(""),
		},
		{
			name:     "a failed download keeps the URL so the plan shows a change",
			apiBody:  storedBodyURL(changed),
			prior:    types.StringValue(body),
			download: func() ([]byte, error) { return nil, errDownload },
			want:     types.StringValue(storedBodyURL(changed)),
		},
		{
			name:      "a download that does not match the hash keeps the URL",
			apiBody:   storedBodyURL(changed),
			prior:     types.StringNull(),
			importing: true,
			download:  func() ([]byte, error) { return []byte(changed[:10]), nil },
			want:      types.StringValue(storedBodyURL(changed)),
		},
		{
			name:    "an inline base64 body is decoded",
			apiBody: padded,
			prior:   types.StringValue(changed),
			want:    types.StringValue(body),
		},
		{
			name:    "a plain body is read as is",
			apiBody: body,
			prior:   types.StringValue(changed),
			want:    types.StringValue(body),
		},
		{
			name:    "a URL that is not a storage URL is read as is",
			apiBody: "https://example.com/body.jsonnet",
			prior:   types.StringValue(body),
			want:    types.StringValue("https://example.com/body.jsonnet"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			downloads := 0
			original := fetchStoredBody
			t.Cleanup(func() { fetchStoredBody = original })
			fetchStoredBody = func(_ context.Context, rawURL string) ([]byte, error) {
				downloads++
				assert.Equal(t, tt.apiBody, rawURL, "readBody must download the URL the API reported")
				if tt.download == nil {
					t.Errorf("unexpected download of %s", rawURL)
					return nil, errDownload
				}
				return tt.download()
			}

			got := readBody(context.Background(), tt.apiBody, tt.prior, tt.importing)

			assert.Equal(t, tt.want, got)
			if tt.download != nil {
				assert.Equal(t, 1, downloads, "expected exactly one download")
			}
		})
	}
}
