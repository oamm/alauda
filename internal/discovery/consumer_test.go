package discovery

import (
	"net/http"
	"strings"
	"testing"
)

func TestConsumerHeaderValidation(t *testing.T) {
	opts := DefaultConsumerOptions()
	for _, test := range []struct {
		label      string
		names      []string
		namespaces []string
		want       Consumer
	}{
		{"case and whitespace", []string{" Service-A_1.2 "}, []string{" Production "}, Consumer{"Service-A_1.2", "Production"}},
		{"only name", []string{"worker"}, nil, Consumer{Name: "worker"}},
		{"only namespace", nil, []string{"prod"}, Consumer{}},
		{"duplicate namespace", []string{"worker"}, []string{"prod", "prod"}, Consumer{}},
		{"empty namespace", []string{"worker"}, []string{""}, Consumer{}},
		{"embedded control", []string{"worker\t"}, nil, Consumer{}},
		{"unicode", []string{"wörker"}, nil, Consumer{}},
		{"max length", []string{strings.Repeat("a", 128)}, nil, Consumer{Name: strings.Repeat("a", 128)}},
		{"over length", []string{strings.Repeat("a", 129)}, nil, Consumer{}},
	} {
		t.Run(test.label, func(t *testing.T) {
			headers := http.Header{}
			for _, name := range test.names {
				headers.Add(ConsumerHeader, name)
			}
			for _, namespace := range test.namespaces {
				headers.Add(ConsumerNamespaceHeader, namespace)
			}
			if got := ConsumerFromHeaders(headers, opts); got != test.want {
				t.Errorf("consumer = %+v, want %+v", got, test.want)
			}
		})
	}
}
