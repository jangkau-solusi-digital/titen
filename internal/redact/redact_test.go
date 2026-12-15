// Testify, table-driven.
package redact_test

import (
	"bytes"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"

	"github.com/jangkau-solusi-digital/titen/internal/redact"
)

func TestRedactor_JSON(t *testing.T) {
	t.Parallel()

	type args struct {
		extra []string
		body  string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given sensitive keys in any case or separator when redacted then replaces their string values",
			args: args{body: `{"user":"sekar","Password":"hunter2","accessToken":"t1","card-number":"4111"}`},
			want: `{"user":"sekar","Password":"[REDACTED]","accessToken":"[REDACTED]","card-number":"[REDACTED]"}`,
		},
		{
			name: "given numbers, objects and arrays under sensitive keys when redacted then replaces them whole",
			args: args{body: `{"pin":123456,"secret":{"a":[1,"}"]},"otp":[1,2],"ok":true}`},
			want: `{"pin":"[REDACTED]","secret":"[REDACTED]","otp":"[REDACTED]","ok":true}`,
		},
		{
			name: "given nested keys and whitespace when redacted then keeps the layout",
			args: args{body: "{\n  \"data\": {\"nik\" : \"3201\", \"name\": \"a\\\"b\"}\n}"},
			want: "{\n  \"data\": {\"nik\" : \"[REDACTED]\", \"name\": \"a\\\"b\"}\n}",
		},
		{
			name: "given string values that look like keys when redacted then leaves them alone",
			args: args{body: `["password",":","token"]`},
			want: `["password",":","token"]`,
		},
		{
			name: "given an extra key from the config when redacted then replaces its value",
			args: args{extra: []string{"email"}, body: `{"email":"a@b.co"}`},
			want: `{"email":"[REDACTED]"}`,
		},
		{
			name: "given a body cut inside a secret value when redacted then closes the placeholder",
			args: args{body: `{"name":"a","password":"hunt`},
			want: `{"name":"a","password":"[REDACTED]"`,
		},
		{
			name: "given a body cut inside a sensitive object when redacted then closes the placeholder",
			args: args{body: `{"secret":{"a":"b`},
			want: `{"secret":"[REDACTED]"`,
		},
		{
			name: "given a body cut right after a sensitive key when redacted then adds the placeholder",
			args: args{body: `{"token":`},
			want: `{"token":"[REDACTED]"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := redact.New(tt.args.extra).JSON([]byte(tt.args.body))

			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestRedactor_Form(t *testing.T) {
	t.Parallel()

	type args struct {
		body string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given sensitive form keys when redacted then replaces their values and keeps the rest",
			args: args{body: "user=sekar&password=hunter2&api%5Fkey=k&flag&refresh_token=x"},
			want: "user=sekar&password=[REDACTED]&api%5Fkey=[REDACTED]&flag&refresh_token=[REDACTED]",
		},
		{
			name: "given no sensitive keys when redacted then returns the body unchanged",
			args: args{body: "user=sekar&page=2"},
			want: "user=sekar&page=2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := redact.New(nil).Form([]byte(tt.args.body))

			assert.Equal(t, tt.want, string(got))
		})
	}
}

func TestRedactor_Sensitive(t *testing.T) {
	t.Parallel()

	type args struct {
		key string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given X-Api-Key when checked then reports true", args: args{key: "X-Api-Key"}, want: true},
		{name: "given X-Auth-Token when checked then reports true", args: args{key: "X-Auth-Token"}, want: true},
		{name: "given client_secret when checked then reports true", args: args{key: "client_secret"}, want: true},
		{name: "given NPWP when checked then reports true", args: args{key: "NPWP"}, want: true},
		{name: "given cvv2 when checked then reports true", args: args{key: "cvv2"}, want: true},
		{name: "given apiKey when checked then reports true", args: args{key: "apiKey"}, want: true},
		{name: "given status_code when checked then reports false", args: args{key: "status_code"}, want: false},
		{name: "given author when checked then reports false", args: args{key: "author"}, want: false},
		{name: "given User-Agent when checked then reports false", args: args{key: "User-Agent"}},
		{name: "given X-Request-Id when checked then reports false", args: args{key: "X-Request-Id"}},
		{name: "given amount when checked then reports false", args: args{key: "amount"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, redact.New(nil).Sensitive(tt.args.key))
		})
	}
}

func TestCredential(t *testing.T) {
	t.Parallel()

	type args struct {
		name string
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{name: "given Authorization when checked then reports true", args: args{name: "Authorization"}, want: true},
		{name: "given proxy-authorization when checked then reports true", args: args{name: "proxy-authorization"}, want: true},
		{name: "given Cookie when checked then reports true", args: args{name: "Cookie"}, want: true},
		{name: "given set-cookie when checked then reports true", args: args{name: "set-cookie"}, want: true},
		{name: "given a sensitive non-credential header when checked then reports false", args: args{name: "x-api-key"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, redact.Credential(tt.args.name))
		})
	}
}

func TestSnakeKey(t *testing.T) {
	t.Parallel()

	type args struct {
		name string
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a canonical header when converted then returns snake_case", args: args{name: "X-Request-Id"}, want: "x_request_id"},
		{name: "given metadata in lower case when converted then returns snake_case", args: args{name: "user-agent"}, want: "user_agent"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, redact.SnakeKey(tt.args.name))
		})
	}
}

func TestTruncate(t *testing.T) {
	t.Parallel()

	type args struct {
		s string
		n int
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{name: "given a short value when truncated then returns it whole", args: args{s: "abc", n: 5}, want: "abc"},
		{name: "given a long value when truncated then cuts it at n bytes", args: args{s: "abcdef", n: 3}, want: "abc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, redact.Truncate(tt.args.s, tt.args.n))
		})
	}
}

func TestAppendJSON(t *testing.T) {
	t.Parallel()

	type args struct {
		body      string
		truncated bool
	}
	tests := []struct {
		name string
		args args
		want string
	}{
		{
			name: "given complete JSON when appended then embeds it compacted",
			args: args{body: "{\n \"a\": 1\n}"},
			want: `{"body":{"a":1}}` + "\n",
		},
		{
			name: "given a truncated body when appended then embeds it as a string",
			args: args{body: `{"a":`, truncated: true},
			want: `{"body":"{\"a\":"}` + "\n",
		},
		{
			name: "given invalid JSON when appended then embeds it as a string",
			args: args{body: "not json"},
			want: `{"body":"not json"}` + "\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			l := zerolog.New(&buf)

			redact.AppendJSON(l.Log(), "body", []byte(tt.args.body), tt.args.truncated).Send()

			assert.Equal(t, tt.want, buf.String())
		})
	}
}
