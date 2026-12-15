package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClassify(t *testing.T) {
	t.Parallel()

	type args struct {
		contentType string
		body        string
	}
	tests := []struct {
		name string
		args args
		want bodyKind
	}{
		{name: "given application/json when classified then it is JSON", args: args{"application/json; charset=utf-8", `{}`}, want: kindJSON},
		{name: "given a +json type when classified then it is JSON", args: args{"application/problem+json", `{}`}, want: kindJSON},
		{name: "given a form type when classified then it is a form", args: args{"application/x-www-form-urlencoded", "a=b"}, want: kindForm},
		{name: "given text/plain when classified then it is text", args: args{"text/plain", "hello"}, want: kindText},
		{name: "given text/plain holding JSON when classified then it is JSON", args: args{"text/plain", ` {"password":"x"}`}, want: kindJSON},
		{name: "given no type and a JSON body when classified then it is JSON", args: args{"", `{"password":"x"}`}, want: kindJSON},
		{name: "given no type and binary bytes when classified then it is skipped", args: args{"", "\x89PNG\r\n\x1a\n"}, want: kindSkip},
		{name: "given multipart when classified then it is skipped", args: args{"multipart/form-data; boundary=x", "--x"}, want: kindSkip},
		{name: "given octet-stream when classified then it is skipped", args: args{"application/octet-stream", "abc"}, want: kindSkip},
		{name: "given a malformed type when classified then it is skipped", args: args{"not a media type;;", "abc"}, want: kindSkip},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := classify(tt.args.contentType, []byte(tt.args.body))

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCapture_Write(t *testing.T) {
	t.Parallel()

	type args struct {
		writes []string
	}
	tests := []struct {
		name          string
		args          args
		want          string
		wantTotal     int64
		wantTruncated bool
	}{
		{
			name: "given writes beyond the cap when written then only the first bytes are kept and the total counted",
			args: args{writes: []string{"ab", "", "cdef", "gh"}}, want: "abcd", wantTotal: 8, wantTruncated: true,
		},
		{
			name: "given writes within the cap when written then everything is kept",
			args: args{writes: []string{"ab", "c"}}, want: "abc", wantTotal: 3,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := &capture{maxBytes: 4}

			for _, w := range tt.args.writes {
				c.write([]byte(w))
			}

			assert.Equal(t, tt.want, string(c.buf))
			assert.Equal(t, tt.wantTotal, c.total)
			assert.Equal(t, tt.wantTruncated, c.truncated())
		})
	}
}
