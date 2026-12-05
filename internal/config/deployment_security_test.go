package config

import "testing"

func TestServerDeploymentBounds(t *testing.T) {
	c := defaultConfig()
	c.Server.DevMode = true
	c.Auth.Enabled = false
	if err := c.Validate(); err == nil {
		t.Fatal("unauthenticated server accepted")
	}
	c.Auth.Enabled = true
	c.SecretProviders.EnableDevelopmentResolution = true
	c.Server.DevMode = false
	if err := c.Validate(); err == nil {
		t.Fatal("production secret resolution accepted")
	}
	c.Storage.Provider = "postgres"
	for _, dsn := range []string{"postgres://db.local/app", "postgres://db.local/app?sslmode=disable", "postgres://fixture:change-me@db.local/app?sslmode=verify-full", "postgres://db.local/app?sslmode=require&sslmode=verify-full"} {
		c.Storage.Connection = dsn
		if c.ValidateStorageTransport() == nil {
			t.Fatal("unsafe production storage accepted")
		}
	}
	c.Storage.Connection = "postgres://db.local/app?sslmode=verify-full"
	if err := c.ValidateStorageTransport(); err != nil {
		t.Fatal(err)
	}
}
