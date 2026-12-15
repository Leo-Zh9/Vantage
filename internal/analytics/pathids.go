package analytics

import "strings"

// CollapseIDs replaces path segments that look like identifiers (UUIDs, long
// hex, numbers, opaque tokens) with ":id", so a top-paths list groups
// /api/rfps/3f9c…/status with every other RFP's status page and never shows
// an id. Segments with a dot (file names, hashed assets) are left alone.
func CollapseIDs(path string) string {
	if !strings.ContainsAny(path, "0123456789@") {
		return path // fast path: no digits, nothing id-like
	}
	parts := strings.Split(path, "/")
	changed := false
	for i, seg := range parts {
		if seg != "" && looksLikeID(seg) {
			parts[i] = ":id"
			changed = true
		}
	}
	if !changed {
		return path
	}
	return strings.Join(parts, "/")
}

// CollapseAfter records everything after the first matching prefix as ":rest",
// for routes whose tail is a credential or a name (signed download links,
// message ids). Prefixes should end in "/".
func CollapseAfter(path string, prefixes []string) string {
	for _, p := range prefixes {
		if strings.HasPrefix(path, p) && len(path) > len(p) {
			return p + ":rest"
		}
	}
	return path
}

func looksLikeID(s string) bool {
	if strings.ContainsRune(s, '@') { // an email address or message id, never kept
		return true
	}
	if strings.ContainsRune(s, '.') {
		return false
	}
	digits, hex, letters := 0, 0, 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digits++
			hex++
		case c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F':
			hex++
			letters++
		case c >= 'g' && c <= 'z' || c >= 'G' && c <= 'Z':
			letters++
		}
	}
	n := len(s)
	switch {
	case digits == n: // 12345
		return true
	case n == 36 && strings.Count(s, "-") == 4 && hex == 32: // UUID
		return true
	case hex == n && n >= 16: // long hex
		return true
	case n >= 20 && digits > 0 && letters > 0: // opaque token (base64, Graph ids)
		return true
	}
	return false
}
