package tabletop

import "testing"

const blessRules = `{"modes": [{"id": "cast", "targeting": {"options": [{"id": "targets", "count": {"kind": "up_to", "value": 3}}]}}],
	"scaling": [{"by": "__CAST_LEVEL", "from": 1, "every": 1, "ops": [{"op": "add_count", "part": "targets", "amount": 1}]}]}`

func TestTargetCap(t *testing.T) {
	for _, c := range []struct {
		name  string
		rules string
		level int
		want  int
		known bool
	}{
		{"Bless at 1st", blessRules, 1, 3, true},
		{"Bless at 3rd", blessRules, 3, 5, true},
		{"no count", `{"modes": [{"targeting": {"options": [{"id": "targets", "count": {"kind": "any"}}]}}]}`, 1, 0, false},
		{"no rules", ``, 1, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, known := targetCap([]byte(c.rules), c.level)
			if got != c.want || known != c.known {
				t.Errorf("got %d %v, want %d %v", got, known, c.want, c.known)
			}
		})
	}
}
