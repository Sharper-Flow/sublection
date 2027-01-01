// Package timestamp parses retrieval timestamps without losing precision.
package timestamp

import (
	"regexp"
	"strings"
	"time"
)

// The retrieval contracts accept lowercase t and z. Go's parser requires
// uppercase but accepts other forms that are not RFC 3339.
var timestampLiteral = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// Parse accepts RFC 3339 timestamps representable by time.Time. Leap seconds
// and significant fractional digits beyond nanoseconds are unsupported.
func Parse(s string) (time.Time, bool) {
	if !timestampLiteral.MatchString(s) {
		return time.Time{}, false
	}
	t, err := time.ParseInLocation(time.RFC3339Nano, strings.ToUpper(s), time.UTC)
	if err != nil {
		return time.Time{}, false
	}
	if dot := strings.IndexByte(s, '.'); dot >= 0 {
		for i := dot + 10; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
			if s[i] != '0' {
				return time.Time{}, false
			}
		}
	}
	return t, true
}
