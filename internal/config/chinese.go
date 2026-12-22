package config

import (
	_ "embed"
	"encoding/json"
)

// zh-CN.json maps the English setting texts in Schema to Simplified Chinese.
// The dashboard imports the same file.
//
//go:embed zh-CN.json
var chineseJSON []byte

var chinese = func() map[string]string {
	var m map[string]string
	if err := json.Unmarshal(chineseJSON, &m); err != nil {
		return nil
	}
	return m
}()

// Chinese returns the Simplified Chinese version of a setting text, or the
// text itself when it has no translation.
func Chinese(text string) string {
	if zh, ok := chinese[text]; ok {
		return zh
	}
	return text
}
