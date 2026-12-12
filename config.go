package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func endpoint(key, value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || strings.TrimRight(u.Path, "/") != "" || u.RawPath != "" || strings.ContainsAny(value, "?#") {
		return nil, fmt.Errorf("%s requiere http(s)://host[:puerto] sin ruta ni credenciales", key)
	}
	if port := u.Port(); port != "" {
		if n, e := strconv.ParseUint(port, 10, 16); e != nil || n == 0 {
			return nil, fmt.Errorf("puerto inválido en %s", key)
		}
	}
	u.Path = ""
	return u, nil
}

var registryHost string
var registryTarget *url.URL

func configureURLs() error {
	web, err := endpoint("PUBLIC_URL", origin)
	if err != nil {
		return err
	}
	origin = web.String()
	public, err := endpoint("REGISTRY_PUBLIC_URL", setting("REGISTRY_PUBLIC_URL", origin))
	if err != nil {
		return err
	}
	registryHost = public.Host
	if registry != "" {
		target, err := endpoint("REGISTRY_URL", registry)
		if err != nil {
			return err
		}
		if strings.EqualFold(target.Host, public.Host) || strings.EqualFold(target.Host, web.Host) {
			return fmt.Errorf("REGISTRY_URL debe apuntar al backend del registro, se detectó un bucle con la URL pública")
		}
		registryTarget = target
		registry = target.String()
	}
	return nil
}

type poolSettings struct {
	open, idle, attempts int
	lifetime, delay      time.Duration
}

func databaseConfig() (*mysql.Config, poolSettings, error) {
	var p poolSettings
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = os.Getenv("MYSQL_ADDR")
	host := os.Getenv("MYSQL_HOST")
	external := cfg.Addr != "" || host != ""
	if cfg.Addr == "" {
		cfg.Addr = net.JoinHostPort(setting("MYSQL_HOST", "mysql"), setting("MYSQL_PORT", "3306"))
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	n, e := strconv.ParseUint(port, 10, 16)
	if err != nil || host == "" || e != nil || n == 0 {
		return nil, p, fmt.Errorf("dirección MySQL inválida, usá host:puerto")
	}
	cfg.User = setting("MYSQL_USER", "sdv")
	cfg.DBName = setting("MYSQL_DATABASE", "sdv")
	secure, err := strconv.ParseBool(setting("MYSQL_TLS", strconv.FormatBool(external)))
	if err != nil {
		return nil, p, fmt.Errorf("MYSQL_TLS requiere true o false")
	}
	if secure {
		cfg.TLS = &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	}
	if file := os.Getenv("MYSQL_CA_FILE"); file != "" {
		if !secure {
			return nil, p, fmt.Errorf("MYSQL_CA_FILE requiere MYSQL_TLS=true")
		}
		pem, err := os.ReadFile(file)
		if err != nil {
			return nil, p, err
		}
		cfg.TLS.RootCAs = x509.NewCertPool()
		if !cfg.TLS.RootCAs.AppendCertsFromPEM(pem) {
			return nil, p, fmt.Errorf("MYSQL_CA_FILE no contiene certificados PEM")
		}
	}
	for _, v := range []struct {
		key, def string
		dest     *int
		min      int
	}{
		{"MYSQL_MAX_OPEN", "6", &p.open, 1}, {"MYSQL_MAX_IDLE", "2", &p.idle, 0}, {"MYSQL_ATTEMPTS", "40", &p.attempts, 1},
	} {
		value, err := strconv.Atoi(setting(v.key, v.def))
		if err != nil || value < v.min {
			return nil, p, fmt.Errorf("%s requiere un entero >= %d", v.key, v.min)
		}
		*v.dest = value
	}
	if p.idle > p.open {
		return nil, p, fmt.Errorf("MYSQL_MAX_IDLE supera MYSQL_MAX_OPEN")
	}
	for _, v := range []struct {
		key, def string
		dest     *time.Duration
	}{
		{"MYSQL_TIMEOUT", "4s", &cfg.Timeout}, {"MYSQL_LIFETIME", "4m", &p.lifetime}, {"MYSQL_RETRY_DELAY", "2s", &p.delay},
	} {
		value, err := time.ParseDuration(setting(v.key, v.def))
		if err != nil || value <= 0 {
			return nil, p, fmt.Errorf("duración inválida en %s", v.key)
		}
		*v.dest = value
	}
	return cfg, p, nil
}
