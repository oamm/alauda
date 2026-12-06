package config

import (
	"errors"
	"time"
)

// AgentCertificatesConfig is deployment-owned. Neither mode changes the Core server certificate.
type AgentCertificatesConfig struct {
	Managed           bool   `yaml:"managed"`
	ExternalCAFile    string `yaml:"externalCAFile"`
	LifetimeHours     int    `yaml:"lifetimeHours"`
	RenewalHours      int    `yaml:"renewalHours"`
	EnrollmentMinutes int    `yaml:"enrollmentMinutes"`
}

func (c AgentCertificatesConfig) Policy() (lifetime, renewal time.Duration, minutes int, err error) {
	hours, window := c.LifetimeHours, c.RenewalHours
	minutes = c.EnrollmentMinutes
	if hours == 0 {
		hours = 30 * 24
	}
	if window == 0 {
		window = 7 * 24
	}
	if minutes == 0 {
		minutes = 15
	}
	if hours < 24 || hours > 90*24 || window < 1 || window >= hours || minutes < 1 || minutes > 15 {
		return 0, 0, 0, errors.New("Agent certificate policy requires a 24–2160 hour lifetime, a shorter positive renewal window, and a 1–15 minute enrollment lifetime")
	}
	return time.Duration(hours) * time.Hour, time.Duration(window) * time.Hour, minutes, nil
}

func (c AgentCertificatesConfig) Enabled() bool { return c.Managed || c.ExternalCAFile != "" }
