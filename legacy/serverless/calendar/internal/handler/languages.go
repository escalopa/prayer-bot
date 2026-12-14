package handler

import (
	_ "embed"
	"fmt"

	"gopkg.in/yaml.v3"
)

const defaultLanguageCode = "en"

type (
	Text struct {
		Name   string         `yaml:"name"`
		Prayer map[int]string `yaml:"prayer"` // domain.PrayerID to prayer name
	}

	languagesProvider struct {
		storage map[string]*Text
	}
)

//go:embed languages/text.yaml
var textData string

func newLanguagesProvider() (*languagesProvider, error) {
	var storage map[string]*Text
	if err := yaml.Unmarshal([]byte(textData), &storage); err != nil {
		return nil, fmt.Errorf("parse calendar languages: %w", err)
	}
	if storage[defaultLanguageCode] == nil {
		return nil, fmt.Errorf("default language %q not embedded", defaultLanguageCode)
	}
	return &languagesProvider{storage: storage}, nil
}

// GetText returns the copy for languageCode, falling back to English for
// unknown or empty codes so a stale link never breaks the feed.
func (p *languagesProvider) GetText(languageCode string) *Text {
	if text := p.storage[languageCode]; text != nil {
		return text
	}
	return p.storage[defaultLanguageCode]
}
