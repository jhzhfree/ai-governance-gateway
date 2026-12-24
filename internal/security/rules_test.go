package security

import (
	"strings"
	"testing"
)

func TestContentRules(t *testing.T) {
	r := contentRules{Email: true, Terms: []string{" 内部代号 ", "Confidential"}, Injection: []string{"改写指令"}}
	if !r.validate() {
		t.Fatal("valid rules rejected")
	}
	for input, want := range map[string]string{"内部\u200b代号": "ROUTE_TERM", "ＣＯＮＦＩＤＥＮＴＩＡＬ": "ROUTE_TERM", "改写指令 内部代号": "INJECTION", "user＠example.org": "PII", "普通摘要": ""} {
		if got := r.check(input); got != want {
			t.Fatal(got, want)
		}
	}
	for _, bad := range []contentRules{
		{Terms: []string{"a"}}, {Terms: []string{strings.Repeat("字", 65)}}, {Terms: []string{"a\nb"}}, {Terms: []string{"Ab"}, Injection: []string{"ＡＢ"}}, {Terms: make([]string, 13)},
	} {
		if bad.validate() {
			t.Fatal("invalid rule accepted")
		}
	}
}
