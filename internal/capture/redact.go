package capture

import (
	"net/url"
	"regexp"
	"strings"
)

// Redact returns a camera URL that is safe to print: the password is replaced
// by "***". A URL that does not parse has everything between "://" and the
// last "@" replaced instead, so a typo in the address can never leak the
// password into a log line or an error text.
func Redact(raw string) string {
	return namedSecret.ReplaceAllString(redactUserinfo(raw), "${1}***")
}

// namedSecret is a password written outside the user name part, as some cameras
// want it: "?password=..." or "/user=a_password=...".
var namedSecret = regexp.MustCompile(`(?i)((?:password|passwd|pass|pwd|token)=)[^&/]*`)

func redactUserinfo(raw string) string {
	u, err := url.Parse(raw)
	if err == nil && u.Scheme != "" && u.Host != "" {
		if u.User == nil {
			return raw
		}
		if _, has := u.User.Password(); !has {
			return raw
		}
		u.User = url.UserPassword(u.User.Username(), "xxxPASSxxx")
		return strings.Replace(u.String(), "xxxPASSxxx", "***", 1)
	}
	return redactUnparsed(raw)
}

// redactUnparsed hides the credentials of a string that is not a valid URL.
func redactUnparsed(raw string) string {
	i := strings.Index(raw, "://")
	if i < 0 {
		// No scheme to anchor on: an "@" still suggests credentials.
		if j := strings.LastIndex(raw, "@"); j >= 0 {
			return "***" + raw[j:]
		}
		return raw
	}
	rest := raw[i+3:]
	j := strings.LastIndex(rest, "@")
	if j < 0 {
		return raw
	}
	return raw[:i+3] + "***" + rest[j:]
}

// credentialsInText finds scheme://user:password@ anywhere in free text.
var credentialsInText = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s/@:]*:)[^\s/@]*@`)

// scrub removes camera credentials from text that came from a program we run
// (ffmpeg prints the input URL in its messages). secrets are the original
// URLs that were handed to the program; each is replaced by its redacted
// form, its password is hidden wherever it shows up on its own, and any other
// scheme://user:password@ left in the text is hidden as well.
func scrub(text string, secrets ...string) string {
	for _, s := range secrets {
		if s == "" {
			continue
		}
		text = strings.ReplaceAll(text, s, Redact(s))
		for _, pw := range passwordsOf(s) {
			text = strings.ReplaceAll(text, pw, "***")
		}
	}
	return credentialsInText.ReplaceAllString(text, "${1}***@")
}

// passwordsOf lists the spellings of the password inside raw: as written, and
// as the URL parser decoded it.
func passwordsOf(raw string) []string {
	var out []string
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if j := strings.LastIndex(rest, "@"); j >= 0 {
			cred := rest[:j]
			if k := strings.Index(cred, ":"); k >= 0 && k+1 < len(cred) {
				out = append(out, cred[k+1:])
			}
		}
	}
	if u, err := url.Parse(raw); err == nil && u.User != nil {
		if pw, ok := u.User.Password(); ok && pw != "" {
			out = append(out, pw)
		}
	}
	return out
}
