package config

import (
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	LogLevelProperty         = "server.logLevel"
	CheckIntervalProperty    = "health.checkInterval"
	PerDestinationProperty   = "health.perDestination"
	WorkerCountProperty      = "health.workerCount"
	DiscoveryEnabledProperty = "discoveryInsights.enabled"
	DiscoveryFlushProperty   = "discoveryInsights.flushInterval"
	ReadTimeoutProperty      = "server.readTimeout"
	WriteTimeoutProperty     = "server.writeTimeout"
)

type OperationalProperty struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Behavior string   `json:"behavior"`
	Options  []string `json:"options,omitempty"`
	Min      int      `json:"min,omitempty"`
	Max      int      `json:"max,omitempty"`
}

var operationalProperties = []OperationalProperty{
	{Key: LogLevelProperty, Label: "Log level", Behavior: "live", Options: []string{"debug", "info", "warn", "error"}},
	{Key: CheckIntervalProperty, Label: "Scheduler interval (seconds)", Behavior: "live", Min: 1, Max: 3600},
	{Key: PerDestinationProperty, Label: "Concurrent checks per destination", Behavior: "live", Min: 1, Max: 256},
	{Key: WorkerCountProperty, Label: "Core health workers", Behavior: "restart", Min: 1, Max: 256},
	{Key: DiscoveryEnabledProperty, Label: "Discovery insights", Behavior: "restart", Options: []string{"true", "false"}},
	{Key: DiscoveryFlushProperty, Label: "Discovery flush interval (seconds)", Behavior: "restart", Min: 1, Max: 3600},
	{Key: ReadTimeoutProperty, Label: "HTTP read timeout (seconds)", Behavior: "restart", Min: 5, Max: 120},
	{Key: WriteTimeoutProperty, Label: "HTTP write timeout (seconds)", Behavior: "restart", Min: 5, Max: 120},
}

type OperationalState struct {
	Properties []OperationalProperty
	Bootstrap  map[string]string
	Origins    map[string]string
	Enforced   map[string]bool
}

func (c *Config) OperationalState() OperationalState {
	// Keep the actual executor defaults for previously unset properties.
	level := strings.ToLower(c.Server.LogLevel)
	if _, err := ParseLogLevel(level); level == "" || err != nil {
		level = "info"
	}
	interval := c.Health.CheckInterval
	if interval <= 0 {
		interval = 10 * time.Second
	}
	limit := c.Health.PerDestination
	if limit <= 0 {
		limit = 2
	}
	return OperationalState{
		Properties: operationalProperties,
		Bootstrap: map[string]string{
			LogLevelProperty:         level,
			CheckIntervalProperty:    strconv.FormatFloat(interval.Seconds(), 'f', -1, 64),
			PerDestinationProperty:   strconv.Itoa(limit),
			WorkerCountProperty:      strconv.Itoa(max(1, c.Health.WorkerCount)),
			DiscoveryEnabledProperty: strconv.FormatBool(c.DiscoveryInsights.Enabled),
			DiscoveryFlushProperty:   strconv.FormatFloat(c.DiscoveryInsights.FlushInterval.Seconds(), 'f', -1, 64),
			ReadTimeoutProperty:      strconv.FormatFloat(c.Server.ReadTimeout.Seconds(), 'f', -1, 64),
			WriteTimeoutProperty:     strconv.FormatFloat(c.Server.WriteTimeout.Seconds(), 'f', -1, 64),
		},
		Origins:  c.OperationalOrigins,
		Enforced: c.EnforcedOperational,
	}
}

func (s OperationalState) Validate(values map[string]string) error {
	for key, value := range values {
		var item *OperationalProperty
		for i := range s.Properties {
			if s.Properties[i].Key == key {
				item = &s.Properties[i]
				break
			}
		}
		if item == nil {
			return fmt.Errorf("unsupported operational setting")
		}
		if len(item.Options) != 0 {
			valid := false
			for _, option := range item.Options {
				if value == option {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("select a supported value for %s", item.Label)
			}
		} else {
			number, err := strconv.Atoi(value)
			if err != nil || strconv.Itoa(number) != value || number < item.Min || number > item.Max {
				return fmt.Errorf("%s must be a whole number from %d to %d", item.Label, item.Min, item.Max)
			}
		}
	}
	return nil
}

func ParseLogLevel(raw string) (slog.Level, error) {
	if raw == "" {
		return slog.LevelInfo, nil
	}
	switch strings.ToLower(raw) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("log level must be debug, info, warn, or error")
	}
}

func (c *Config) operationalSources(raw []byte) error {
	for _, item := range operationalProperties {
		c.OperationalOrigins[item.Key] = "Default"
	}
	if len(raw) == 0 {
		return nil
	}
	var file map[string]yaml.Node
	if err := yaml.Unmarshal(raw, &file); err != nil {
		return err
	}
	for _, item := range operationalProperties {
		section, key, _ := strings.Cut(item.Key, ".")
		content := file[section].Content
		for i := 0; i+1 < len(content); i += 2 {
			if content[i].Value == key {
				c.OperationalOrigins[item.Key] = "Configuration file"
			}
		}
	}
	return nil
}
