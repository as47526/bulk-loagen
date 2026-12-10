// Package config loads the bulk-loagen configuration from a YAML file and the environment.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Ways to authenticate the requests to NetBox.
const (
	// AuthToken uses one API token for every request (netbox-token or NETBOX_TOKEN).
	AuthToken = "token"
	// AuthForward passes on the NetBox session cookie or the Authorization header of the caller, so
	// every user sees exactly what NetBox lets them see. The service must run under the NetBox host
	// name for the browser to send the session cookie.
	AuthForward = "forward"
)

// DefaultPaths are tried in order when no configuration file is given.
var DefaultPaths = []string{"/config.yaml", "config.yaml"}

// Config is the service configuration. Keys are the YAML keys.
type Config struct {
	// ListenAddr is the address the HTTP server listens on (default :8080).
	ListenAddr string `yaml:"listen-addr"`
	// BasePath is the path prefix behind a reverse proxy, for example /loa (default: none).
	BasePath string `yaml:"base-path"`

	// NetBoxHost (host[:port], env NETBOX_HOST) and NetBoxScheme (http or https, env NETBOX_SCHEME,
	// default https) address the NetBox API.
	NetBoxHost   string `yaml:"netbox-host"`
	NetBoxScheme string `yaml:"netbox-scheme"`
	// NetBoxAuth is token (default) or forward.
	NetBoxAuth string `yaml:"netbox-auth"`
	// NetBoxToken is the API token for netbox-auth token (env NETBOX_TOKEN), v1 or v2 ("nbt_...").
	NetBoxToken string `yaml:"netbox-token"`
	// NetBoxSessionCookie is the name of the session cookie passed on with netbox-auth forward
	// (default sessionid, the Django default that NetBox uses).
	NetBoxSessionCookie string `yaml:"netbox-session-cookie"`
	// NetBoxPublicURL is NetBox as browsers reach it, for links and the login redirect
	// (default netbox-scheme://netbox-host).
	NetBoxPublicURL string `yaml:"netbox-public-url"`
	// NetBoxTimeout limits each request to NetBox (default 15s).
	NetBoxTimeout time.Duration `yaml:"netbox-timeout"`

	// Tenants maps the slug of a NetBox tenant to the sender of the LOA. The tenant of the device
	// counts, then the tenant of its rack, then "default".
	Tenants map[string]Tenant `yaml:"tenants"`
}

// Tenant is the sender printed on a LOA.
type Tenant struct {
	Name   string `yaml:"name"`
	Short  string `yaml:"short"`
	Street string `yaml:"street"`
	City   string `yaml:"city"`
	NOC    string `yaml:"noc"`
	Email  string `yaml:"email"`
	Phone  string `yaml:"phone"`
	// ExpiryDays is how many days an unused LOA stays valid (default 60).
	ExpiryDays int `yaml:"expirydays"`
	// Expiry is the key the upstream code declared while its sample used expirydays; it is still read.
	Expiry int `yaml:"expiry"`
}

// NetBoxURL is the base URL of the NetBox API.
func (c *Config) NetBoxURL() string { return c.NetBoxScheme + "://" + c.NetBoxHost }

// Load reads the configuration from path, or from the first of DefaultPaths that exists.
func Load(path string) (*Config, error) {
	paths := DefaultPaths
	if path != "" {
		paths = []string{path}
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) && path == "" {
			continue
		}
		if err != nil {
			return nil, err
		}
		cfg, err := Parse(data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		return cfg, nil
	}
	return nil, fmt.Errorf("no configuration file found (tried %s)", strings.Join(paths, ", "))
}

// Parse decodes a configuration, applies the environment and the defaults, and validates the result.
// Unknown keys are an error, so a misspelt key cannot be silently ignored.
func Parse(data []byte) (*Config, error) {
	cfg := &Config{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	for env, field := range map[string]*string{
		"NETBOX_HOST":   &cfg.NetBoxHost,
		"NETBOX_SCHEME": &cfg.NetBoxScheme,
		"NETBOX_TOKEN":  &cfg.NetBoxToken,
	} {
		if v, ok := os.LookupEnv(env); ok && v != "" {
			*field = v
		}
	}
	if err := cfg.normalize(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) normalize() error {
	if c.ListenAddr == "" {
		c.ListenAddr = ":8080"
	}

	c.BasePath = strings.TrimRight(c.BasePath, "/")
	if c.BasePath != "" && (!strings.HasPrefix(c.BasePath, "/") || strings.ContainsAny(c.BasePath, "{}?#% \t")) {
		return fmt.Errorf("base-path %q must start with / and contain no spaces, braces, ?, # or %%", c.BasePath)
	}

	if c.NetBoxHost == "" {
		return errors.New("netbox-host (or NETBOX_HOST) is required")
	}
	if c.NetBoxScheme == "" {
		c.NetBoxScheme = "https"
	}
	if c.NetBoxScheme != "http" && c.NetBoxScheme != "https" {
		return fmt.Errorf("netbox-scheme %q must be http or https", c.NetBoxScheme)
	}

	switch c.NetBoxAuth {
	case "", AuthToken:
		c.NetBoxAuth = AuthToken
		if c.NetBoxToken == "" {
			return errors.New("netbox-token (or NETBOX_TOKEN) is required with netbox-auth token")
		}
	case AuthForward:
		if c.NetBoxToken != "" {
			return errors.New("netbox-token is not used with netbox-auth forward; remove it")
		}
	default:
		return fmt.Errorf("netbox-auth %q must be %s or %s", c.NetBoxAuth, AuthToken, AuthForward)
	}
	if c.NetBoxSessionCookie == "" {
		c.NetBoxSessionCookie = "sessionid"
	}

	if c.NetBoxPublicURL == "" {
		c.NetBoxPublicURL = c.NetBoxURL()
	} else {
		u, err := url.Parse(c.NetBoxPublicURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("netbox-public-url %q must be an http or https URL", c.NetBoxPublicURL)
		}
		c.NetBoxPublicURL = strings.TrimRight(c.NetBoxPublicURL, "/")
	}

	if c.NetBoxTimeout <= 0 {
		c.NetBoxTimeout = 15 * time.Second
	}

	if len(c.Tenants) == 0 {
		return errors.New("tenants: at least one sender is required")
	}
	for slug, t := range c.Tenants {
		for key, v := range map[string]string{
			"name": t.Name, "short": t.Short, "street": t.Street, "city": t.City, "noc": t.NOC, "email": t.Email,
		} {
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("tenants.%s.%s is required", slug, key)
			}
		}
		if t.ExpiryDays == 0 {
			t.ExpiryDays = t.Expiry
		}
		if t.ExpiryDays == 0 {
			t.ExpiryDays = 60
		}
		if t.ExpiryDays < 0 {
			return fmt.Errorf("tenants.%s.expirydays must be positive", slug)
		}
		c.Tenants[slug] = t
	}
	return nil
}
