package discovery

import (
	"net/http"
	"strings"
)

type ConsumerOptions struct {
	Enabled                    bool `yaml:"enabled"`
	MaxConsumersPerService     int  `yaml:"maxConsumersPerService"`
	MaxConsumerRelationships   int  `yaml:"maxConsumerRelationships"`
	MaxConsumerNameLength      int  `yaml:"maxConsumerNameLength"`
	MaxConsumerNamespaceLength int  `yaml:"maxConsumerNamespaceLength"`
}

func DefaultConsumerOptions() ConsumerOptions {
	return ConsumerOptions{Enabled: true, MaxConsumersPerService: 1000, MaxConsumerRelationships: 100000, MaxConsumerNameLength: 128, MaxConsumerNamespaceLength: 128}
}

type Consumer struct {
	Name      string
	Namespace string
}

const ConsumerHeader = "X-Alauda-Consumer"
const ConsumerNamespaceHeader = "X-Alauda-Consumer-Namespace"

// ConsumerFromHeaders accepts identity metadata only. It does not participate in authorization.
func ConsumerFromHeaders(headers http.Header, options ConsumerOptions) Consumer {
	if !options.Enabled {
		return Consumer{}
	}
	single := func(key string, maxLength int, required bool) (string, bool) {
		values := headers.Values(key)
		if len(values) == 0 && !required {
			return "", true
		}
		if len(values) != 1 || strings.ContainsFunc(values[0], func(r rune) bool { return r < 32 || r == 127 }) {
			return "", false
		}
		value := strings.TrimSpace(values[0])
		if len(value) == 0 || len(value) > maxLength {
			return "", false
		}
		for _, c := range value {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
				return "", false
			}
		}
		return value, true
	}
	name, ok := single(ConsumerHeader, options.MaxConsumerNameLength, true)
	if !ok {
		return Consumer{}
	}
	namespace, ok := single(ConsumerNamespaceHeader, options.MaxConsumerNamespaceLength, false)
	if !ok {
		return Consumer{}
	}
	return Consumer{Name: name, Namespace: namespace}
}

type ConsumerActivity struct {
	Consumer Consumer
	Activity Activity
}

func addActivity(a, b Activity) Activity {
	a.Count += min(b.Count, maxCount-a.Count)
	if a.First.IsZero() || (!b.First.IsZero() && b.First.Before(a.First)) {
		a.First = b.First
	}
	if b.Last.After(a.Last) {
		a.Last = b.Last
	}
	return a
}
