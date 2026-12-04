package browser

import "testing"

func TestWorkspaceResponseErrorsExposeOnlyNumericCodes(t *testing.T) {
	for _, test := range []struct {
		body string
		code int64
	}{
		{`{"error":{"code":120000,"message":"private credential","ticket":"private-token"}}`, 120000},
		{`{"code":"10001","message":"private credential"}`, 10001},
		{`{"error":10001}`, 10001},
		{`{"error":{"code":"password-secret"}}`, 0},
		{`{"code":123456789012345,"access_token":"secret"}`, 0},
		{`{"access_token":"private","data":{"code":999}}`, 0},
		{`<html>private</html>`, 0},
	} {
		if got := workspaceResponseErrorCode([]byte(test.body)); got != test.code {
			t.Fatalf("unexpected code %d", got)
		}
	}
}
