package engine

import (
	"strings"
	"sync/atomic"
)

var currentLanguage atomic.Value

func init() {
	currentLanguage.Store("tr")
}

// SetLanguage updates the active backend console/progress language ("tr" or "en").
func SetLanguage(lang string) {
	norm := strings.ToLower(strings.TrimSpace(lang))
	if norm == "en" {
		currentLanguage.Store("en")
		return
	}
	currentLanguage.Store("tr")
}

// GetLanguage returns the active backend language ("tr" or "en").
func GetLanguage() string {
	if v, ok := currentLanguage.Load().(string); ok && v == "en" {
		return "en"
	}
	return "tr"
}

// IsEnglish reports whether backend engine messages should use English.
func IsEnglish() bool {
	return GetLanguage() == "en"
}

// Tr returns enText when English is active, otherwise trText.
func Tr(trText, enText string) string {
	if IsEnglish() {
		return enText
	}
	return trText
}
