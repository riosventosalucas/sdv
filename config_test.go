package main

import "testing"

func TestRegistryURLs(t *testing.T) {
	oldOrigin, oldRegistry, oldHost, oldTarget := origin, registry, registryHost, registryTarget
	defer func() { origin, registry, registryHost, registryTarget = oldOrigin, oldRegistry, oldHost, oldTarget }()
	origin = "https://git.example.org/"
	registry = "http://registry:5000/"
	t.Setenv("REGISTRY_PUBLIC_URL", "")
	if err := configureURLs(); err != nil || registryHost != "git.example.org" || registry != "http://registry:5000" {
		t.Fatal(err, registryHost, registry)
	}
	t.Setenv("REGISTRY_PUBLIC_URL", "https://images.example.org:5443/")
	if err := configureURLs(); err != nil || registryHost != "images.example.org:5443" {
		t.Fatal(err, registryHost)
	}
	for _, value := range []string{"ftp://bad", "https://user:pw@host", "http://host/v2/", "https://host?key=123", "http://registry:5000", "http://host:70000"} {
		t.Setenv("REGISTRY_PUBLIC_URL", value)
		if configureURLs() == nil {
			t.Errorf("se aceptó %q", value)
		}
	}
}

func TestMySQLSettings(t *testing.T) {
	for _, k := range []string{"MYSQL_ADDR", "MYSQL_HOST", "MYSQL_PORT", "MYSQL_TLS", "MYSQL_CA_FILE", "MYSQL_MAX_OPEN", "MYSQL_MAX_IDLE", "MYSQL_ATTEMPTS", "MYSQL_TIMEOUT", "MYSQL_LIFETIME", "MYSQL_RETRY_DELAY"} {
		t.Setenv(k, "")
	}
	cfg, p, err := databaseConfig()
	if err != nil || cfg.Addr != "mysql:3306" || cfg.TLS != nil || p.open != 6 {
		t.Fatal(err)
	}
	t.Setenv("MYSQL_HOST", "db.internal")
	t.Setenv("MYSQL_PORT", "3307")
	cfg, _, err = databaseConfig()
	if err != nil || cfg.Addr != "db.internal:3307" || cfg.TLS == nil || cfg.TLS.ServerName != "db.internal" {
		t.Fatal(err)
	}
	t.Setenv("MYSQL_ADDR", "primary:3308")
	cfg, _, err = databaseConfig()
	if err != nil || cfg.Addr != "primary:3308" {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"MYSQL_ADDR": "bad", "MYSQL_TLS": "unknown", "MYSQL_MAX_OPEN": "0", "MYSQL_MAX_IDLE": "7", "MYSQL_TIMEOUT": "-1s", "MYSQL_CA_FILE": "missing.pem"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, _, err := databaseConfig(); err == nil {
				t.Fatal("valor inválido aceptado")
			}
		})
	}
}
