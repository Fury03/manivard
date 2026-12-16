package webhook

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	secret := NewSecret()
	if !strings.HasPrefix(secret, "whsec_") || len(secret) != 70 {
		t.Fatalf("secret %q", secret)
	}
	at := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	body := []byte(`{"id":"evt_1","type":"deposit.credited"}`)
	sig := Sign(secret, at, body)

	tests := []struct {
		name   string
		secret string
		header string
		body   []byte
		now    time.Time
		want   error
	}{
		{"good", secret, sig, body, at.Add(time.Minute), nil},
		{"rotation: second v1 matches", secret, sig[:strings.Index(sig, ",")] + ",v1=00ff," + sig[strings.Index(sig, ",")+1:], body, at, nil},
		{"other secret", NewSecret(), sig, body, at, ErrMismatch},
		{"body changed", secret, sig, []byte(`{"id":"evt_2","type":"deposit.credited"}`), at, ErrMismatch},
		{"too old", secret, sig, body, at.Add(6 * time.Minute), ErrTooOld},
		{"from the future", secret, sig, body, at.Add(-6 * time.Minute), ErrTooOld},
		{"no timestamp", secret, "v1=abc", body, at, ErrMalformed},
		{"no signature", secret, "t=1", body, at, ErrMalformed},
		{"two timestamps", secret, "t=1,t=2,v1=ab", body, at, ErrMalformed},
		{"garbage", secret, "hello", body, at, ErrMalformed},
		{"empty", secret, "", body, at, ErrMalformed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := Verify(tc.secret, tc.header, tc.body, tc.now, 0); !errors.Is(err, tc.want) {
				t.Fatalf("Verify = %v, want %v", err, tc.want)
			}
		})
	}
}
