package fetcher

import (
	"context"
	"testing"
)

func TestValidatePublicURL(t *testing.T) {
	ctx := context.Background()
	valid := []string{
		"https://93.184.216.34/article",
		"http://93.184.216.34:8080/path?x=1",
		"https://[2606:4700:4700::1111]/",
	}
	for _, rawURL := range valid {
		if _, err := ValidatePublicURL(ctx, rawURL); err != nil {
			t.Fatalf("expected %s to be valid: %v", rawURL, err)
		}
	}
	invalid := []string{
		"",
		"/relative",
		"file:///etc/passwd",
		"ftp://93.184.216.34/a",
		"https://user@93.184.216.34/a",
		"http://localhost/a",
		"http://localhost./a",
		"http://127.0.0.1/a",
		"http://10.0.0.1/a",
		"http://172.16.0.1/a",
		"http://192.168.1.1/a",
		"http://169.254.169.254/latest/meta-data",
		"http://100.64.0.1/a",
		"http://[::1]/a",
		"http://[fc00::1]/a",
		"http://[fe80::1]/a",
	}
	for _, rawURL := range invalid {
		if _, err := ValidatePublicURL(ctx, rawURL); err == nil {
			t.Fatalf("expected %s to be rejected", rawURL)
		}
	}
}
