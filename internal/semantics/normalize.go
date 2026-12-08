package semantics

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
)

// Messages from providers repeat with different identifiers in them: a
// request ID, a timestamp, the resource's own name. Normalize replaces those
// with placeholders so that the same failure on a thousand resources reads
// as one message.
var normalizers = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`), "<id>"},
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})`), "<time>"},
	// Cloud resource paths: Azure resource IDs, ARNs, quoted paths.
	{regexp.MustCompile(`(?i)/subscriptions/[^\s"',;)]+`), "<resource>"},
	{regexp.MustCompile(`'[^']*/[^']*'|"arn:[^"]*"|arn:[A-Za-z0-9:/_\-.]+`), "<resource>"},
	{regexp.MustCompile(`(?i)\b(request ?id|host ?id|trace ?id|correlation ?id|activity ?id)(:|=)\s*[^\s,]+`), "$1=<id>"},
	{regexp.MustCompile(`\b([a-z]{2}-[a-z]+-\d)[a-z]\b`), "$1<zone>"},
	{regexp.MustCompile(`\b[A-Za-z0-9]*\d[A-Za-z0-9]{7,}\b|\b\d{4,}\b`), "<id>"},
}

// maxErrorText bounds a normalized message. Long messages differ mostly in
// their tails, and the head is what identifies the failure.
const maxErrorText = 300

// Normalize reduces a message to the text shared by every occurrence of the
// same failure. names are replaced first: the object's own name and external
// name appear in most of its messages.
func Normalize(msg string, names ...string) string {
	for _, n := range names {
		if len(n) >= 4 {
			msg = strings.ReplaceAll(msg, n, "<name>")
		}
	}
	for _, n := range normalizers {
		msg = n.re.ReplaceAllString(msg, n.with)
	}
	msg = strings.Join(strings.Fields(msg), " ")
	if len(msg) > maxErrorText {
		msg = msg[:maxErrorText]
	}
	return msg
}

// ErrorID is a short stable name for a normalized message, usable in a filter.
func ErrorID(normalized string) string {
	h := fnv.New32a()
	h.Write([]byte(normalized))
	return fmt.Sprintf("%08x", h.Sum32())
}
