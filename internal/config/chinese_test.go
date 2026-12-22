package config

import "testing"

// CPA's panel and the dashboard default to Chinese, so every setting needs a translation.
func TestSchemaIsTranslated(t *testing.T) {
	used := map[string]bool{}
	for _, f := range Schema() {
		for _, text := range []string{f.Description, f.Effect} {
			used[text] = true
			if Chinese(text) == text {
				t.Errorf("%s: zh-CN.json has no translation for %q", f.Name, text)
			}
		}
	}
	for text := range chinese {
		if !used[text] {
			t.Errorf("zh-CN.json: unused entry %q", text)
		}
	}
	if got := Chinese("untranslated"); got != "untranslated" {
		t.Errorf("fallback = %q", got)
	}
}
