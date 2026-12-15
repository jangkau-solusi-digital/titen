// Testify, table-driven.
package clientip_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/clientip"
)

func TestResolve(t *testing.T) {
	t.Parallel()

	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}

	type args struct {
		remoteAddr string
		trusted    []netip.Prefix
		xff        []string
	}
	tests := []struct {
		name        string
		args        args
		want        string
		wantXFFRead bool
	}{
		{
			name:        "given a trusted peer when X-Forwarded-For has hops then returns the first untrusted hop from the right",
			args:        args{remoteAddr: "10.0.0.1:5000", trusted: trusted, xff: []string{"6.6.6.6, 1.2.3.4", "10.0.0.2"}},
			want:        "1.2.3.4",
			wantXFFRead: true,
		},
		{
			name: "given an untrusted peer when resolved then returns the peer without reading X-Forwarded-For",
			args: args{remoteAddr: "8.8.8.8:5000", trusted: trusted, xff: []string{"1.2.3.4"}},
			want: "8.8.8.8",
		},
		{
			name: "given no trusted proxies when resolved then returns the peer without reading X-Forwarded-For",
			args: args{remoteAddr: "10.0.0.1:5000", xff: []string{"1.2.3.4"}},
			want: "10.0.0.1",
		},
		{
			name:        "given garbage in X-Forwarded-For when resolved then stops at the last verified hop",
			args:        args{remoteAddr: "10.0.0.1", trusted: trusted, xff: []string{"garbage, 10.0.0.2"}},
			want:        "10.0.0.2",
			wantXFFRead: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			read := false

			got := clientip.Resolve(tt.args.remoteAddr, tt.args.trusted, func() []string {
				read = true
				return tt.args.xff
			})

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantXFFRead, read)
		})
	}
}

func TestParsePrefixes(t *testing.T) {
	t.Parallel()

	type args struct {
		cidrs []string
	}
	tests := []struct {
		name    string
		args    args
		want    []string
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name:    "given CIDRs and single addresses when parsed then returns masked prefixes",
			args:    args{cidrs: []string{"10.0.0.0/8", " 192.168.1.7 ", "::1", "::ffff:1.2.3.4"}},
			want:    []string{"10.0.0.0/8", "192.168.1.7/32", "::1/128", "1.2.3.4/32"},
			wantErr: assert.NoError,
		},
		{
			name: "given an invalid entry when parsed then returns an error naming it",
			args: args{cidrs: []string{"not-an-ip"}},
			wantErr: func(t assert.TestingT, err error, _ ...any) bool {
				return assert.ErrorContains(t, err, `invalid trusted proxy "not-an-ip"`)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := clientip.ParsePrefixes(tt.args.cidrs)

			tt.wantErr(t, err)
			assert.Equal(t, tt.want, prefixStrings(got))
		})
	}
}

func prefixStrings(ps []netip.Prefix) []string {
	if ps == nil {
		return nil
	}

	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.String())
	}

	return out
}
