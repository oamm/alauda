package health

import (
	"errors"
	"net"
	"strconv"
	"strings"

	"github.com/company/service-registry/internal/address"
)

func ValidateDirectTarget(t Target) error {
	p, ok := providerFor(t.Check.GetType())
	if !ok || t.EnvironmentID == "" || t.EnvironmentID == All {
		return errors.New("Select an environment and a supported check protocol.")
	}
	if _, err := normalizeHost(t.Address); err != nil {
		return err
	}
	config := t.Check.GetMetadata()
	if p.ID == "dns" {
		if t.Port != 0 || net.ParseIP(t.Address) != nil || t.Path != "" ||
			config["recordName"] != "" && !strings.EqualFold(config["recordName"], t.Address) {
			return errors.New("Use one DNS query name without a port or path.")
		}
	} else if t.Port < 1 || t.Port > 65535 || config["portOverride"] != "" && config["portOverride"] != strconv.Itoa(int(t.Port)) {
		return errors.New("Use one destination port between 1 and 65535.")
	}
	if p.ID == "http" || p.ID == "https" {
		if fixed := fixedHTTPDefinition(config[OperationKey]); fixed != nil && t.Path != "" && t.Path != fixed.Path {
			return errors.New("Use the predefined HTTP path for this operation.")
		}
		if len(t.Path) > 2048 || address.ValidatePath(t.Path) != nil || strings.Contains(t.Path, "@") ||
			config["path"] != "" && t.Path != "" && config["path"] != t.Path {
			return errors.New("Use one HTTP path without an authority, query or fragment.")
		}
	} else if t.Path != "" {
		return errors.New("This protocol does not use an HTTP path.")
	}
	return nil
}
