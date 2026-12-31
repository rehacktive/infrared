package storage

import "testing"

func TestS3CredentialSource(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "server-id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "server-secret")
	cfg := S3Options{Bucket: "demo", Region: "us-west-1"}
	old := cfg
	old.auth = savedS3Credentials{box: "old"}
	if err := cfg.configureCredentials(t.Context(), nil, old, CredentialInput{Mode: "server"}); err != nil || cfg.auth.box != "" {
		t.Fatal(err)
	}
	backend, err := cfg.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got, err := backend.Client.Options().Credentials.Retrieve(t.Context())
	if err != nil || got.AccessKeyID != "server-id" {
		t.Fatal(err)
	}
}
