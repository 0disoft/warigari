package application

import (
	"fmt"
	"strings"
	"testing"

	"warigari/internal/domain"
)

func TestRequestIDMatchesCommandContract(t *testing.T) {
	const valid = "req_01234567-89ab-4cde-8012-3456789abcde"
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{ID("req"), true}, {domain.ID("req"), true}, {valid, true},
		{strings.Replace(valid, "-8012", "-b012", 1), true},
		{strings.Replace(valid, "-8012", "-c012", 1), false},
		{strings.Replace(valid, "-4cde", "-5cde", 1), false},
		{strings.Replace(valid, "89ab", "89AB", 1), false},
		{valid + ".json", false}, {"", false}, {ID("plan"), false},
	} {
		raw := fmt.Sprintf(`{"apiVersion":1,"requestId":%q,"command":"version","mode":"execute","arguments":{}}`, tc.id)
		_, err := DecodeRequest([]byte(raw))
		if (err == nil) != tc.want || ValidRequestID(tc.id) != tc.want || domain.ValidRequestID(tc.id) != tc.want {
			t.Errorf("request %q: want valid=%v, schema error=%v", tc.id, tc.want, err)
		}
	}
}
