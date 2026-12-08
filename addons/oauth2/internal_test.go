package oauth2

import "testing"

func TestDefaultHTTPClientHasTimeout(t *testing.T) {
	if defaultHTTPClient.Timeout <= 0 {
		t.Fatal("default token-exchange client has no timeout")
	}
}
