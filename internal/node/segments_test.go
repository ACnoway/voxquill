package node

import (
	"reflect"
	"strings"
	"testing"
)

func TestSegments(t *testing.T) {
	for _, tc := range []struct {
		input string
		limit int
		want  []string
	}{
		{" \t\n", 8, nil},
		{" 你好，世界！再见啦。 ", 7, []string{"你好，世界！", "再见啦。"}},
		{"a, long word here", 9, []string{"a, long", "word here"}},
		{"abc. def ghij", 8, []string{"abc.", "def ghij"}},
		{"\n一二三\n 四五六七\n", 6, []string{"一二三", "四五六七"}},
		{strings.Repeat("🐬", 10), 4, []string{"🐬🐬🐬🐬", "🐬🐬🐬🐬", "🐬🐬"}},
	} {
		if got := segments(tc.input, tc.limit); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("segments(%q, %d) = %q; want %q", tc.input, tc.limit, got, tc.want)
		}
	}
}
