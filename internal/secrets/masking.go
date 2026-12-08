package secrets

import "strings"

func MaskPreview(value []byte, suffix bool) string {
	const mask = "••••••••"
	if !suffix || len(value) < 12 || len(value) > 8192 || strings.Contains(string(value), "://") || strings.HasPrefix(string(value), "-----") {
		return mask
	}
	for _, b := range value {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.ContainsRune("_-+/=", rune(b))) {
			return mask
		}
	}
	return mask + string(value[len(value)-4:])
}
