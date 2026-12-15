package redact_test

import (
	"errors"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/redact"
)

func TestURL(t *testing.T) {
	t.Parallel()

	type args struct {
		rawURL string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given no query when redacted then returns the URL unchanged",
			args: args{rawURL: "https://x/v1/orders"},
			want: "https://x/v1/orders",
		},
		{
			name: "given client and server secret keys when redacted then replaces their values",
			args: args{rawURL: "https://x/cb?X-Amz-Signature=g&code=c&otp=1&card-number=4&page=2"},
			want: "https://x/cb?X-Amz-Signature=REDACTED&code=REDACTED&otp=REDACTED&card-number=REDACTED&page=2",
		},
		{
			name: "given user info and a fragment when redacted then drops both",
			args: args{rawURL: "https://user:pw@x/p?q=1#frag"},
			want: "https://x/p?q=1",
		},
		{
			name: "given a secret key without a value when redacted then keeps it",
			args: args{rawURL: "https://x/p?token"},
			want: "https://x/p?token",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			u, err := url.Parse(tt.args.rawURL)
			assert.NoError(t, err)

			assert.Equal(t, tt.want, redact.URL(u))
		})
	}

	t.Run("given no URL when redacted then returns an empty string", func(t *testing.T) {
		t.Parallel()

		assert.Empty(t, redact.URL(nil))
	})
}

func TestURLError(t *testing.T) {
	t.Parallel()

	type args struct {
		err error
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given a url.Error when redacted then hides its secret query values",
			args: args{err: &url.Error{Op: "Get", URL: "https://x/p?api_key=k&page=2", Err: errors.New("refused")}},
			want: `Get "https://x/p?api_key=REDACTED&page=2": refused`,
		},
		{
			name: "given another error when redacted then returns it unchanged",
			args: args{err: assert.AnError},
			want: assert.AnError.Error(),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.EqualError(t, redact.URLError(tt.args.err), tt.want)
		})
	}
}
