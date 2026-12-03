package connectivity

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"time"
)

// EgressConfig describes fixed, operator-approved destinations. It is a
// policy/health adapter, not a generic TCP proxy and never accepts a caller
// supplied destination.
type EgressConfig struct {
	MySQLDestination string
	MySQLPort        int
	RedisDestination string
	RedisPort        int
	TLSRequired      bool
	MaxConnections   int
}

func (c EgressConfig) Validate() error {
	if c.MySQLDestination == "" || c.RedisDestination == "" || c.MySQLPort != 3306 || c.RedisPort != 6379 || c.MaxConnections <= 0 || !c.TLSRequired {
		return fmt.Errorf("fixed TLS-protected egress configuration is required")
	}
	if net.ParseIP(c.MySQLDestination) == nil && net.ParseIP(c.RedisDestination) == nil {
		// Hostnames are accepted only as operator configuration; callers cannot
		// override them. Production DNS/TLS identity must be independently pinned.
	}
	return nil
}

func (c EgressConfig) MySQLAddress() (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	return net.JoinHostPort(c.MySQLDestination, strconv.Itoa(c.MySQLPort)), nil
}
func (c EgressConfig) RedisAddress() (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	return net.JoinHostPort(c.RedisDestination, strconv.Itoa(c.RedisPort)), nil
}

func (c EgressConfig) Probe(ctx context.Context, network, service string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	var address string
	switch service {
	case "mysql":
		address, _ = c.MySQLAddress()
	case "redis":
		address, _ = c.RedisAddress()
	default:
		return fmt.Errorf("service is not approved")
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, network, address)
	if err != nil {
		return fmt.Errorf("approved %s egress unavailable: %w", service, err)
	}
	return conn.Close()
}
