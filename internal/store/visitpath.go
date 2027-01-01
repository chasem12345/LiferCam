package store

import (
	"encoding/base64"
	"net/url"
)

// VisitPath is a visit's page as a plain path, with no "?": Home Assistant's
// app panel passes on a path and nothing after it (the alert's tap). A visit's
// id holds the camera's name, which may hold anything, so it goes in base64:
// only letters, digits, "-" and "_". VisitID reads it back.
func VisitPath(run, id string) string {
	return "/visit/" + url.PathEscape(run) + "/" + base64.RawURLEncoding.EncodeToString([]byte(id))
}

// VisitID reads the last part of a VisitPath.
func VisitID(part string) (string, bool) {
	id, err := base64.RawURLEncoding.DecodeString(part)
	return string(id), err == nil && len(id) > 0
}
