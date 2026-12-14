package tabletop

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/humoroushorse/go_dnd/internal/httpx"
)

func movesBody(t *testing.T, moves string) fields {
	t.Helper()
	var f fields
	if err := json.Unmarshal([]byte(`{"moves": `+moves+`}`), &f); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestParseMoves(t *testing.T) {
	first, second := uuid.New(), uuid.New()
	moves, err := parseMoves(movesBody(t, fmt.Sprintf(`[{"token_id": %q, "x": 1, "y": 2.5}, {"token_id": %q, "x": 0, "y": 0}]`, first, second)))
	if err != nil {
		t.Fatal(err)
	}
	if len(moves) != 2 || moves[0].TokenID != first || moves[0].X != 1 || moves[0].Y != 2.5 || moves[0].Path != nil || moves[1].TokenID != second {
		t.Errorf("two moves, in order: got %+v", moves)
	}

	many := make([]string, maxMoves+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"token_id": %q, "x": 0, "y": 0}`, uuid.New())
	}
	cases := []struct {
		name, moves, want string
	}{
		{"none", `[]`, "moves: 1 to 50 tokens"},
		{"too many", "[" + strings.Join(many, ",") + "]", "moves: 1 to 50 tokens"},
		{"not a list", `{"x": 1}`, "moves:"},
		{"null", `null`, "moves can't be null"},
		{"no token", `[{"x": 1, "y": 1}]`, "moves[0]: token_id: field required"},
		{"no y", fmt.Sprintf(`[{"token_id": %q, "x": 1}]`, first), "moves[0]: y: field required"},
		{"extra field", fmt.Sprintf(`[{"token_id": %q, "x": 1, "y": 1, "layer": "dm"}]`, first), "moves[0].layer: extra field not permitted"},
		{"twice", fmt.Sprintf(`[{"token_id": %q, "x": 1, "y": 1}, {"token_id": %q, "x": 2, "y": 2}]`, first, first), "moves[1]: token " + first.String() + " is in moves twice"},
		{"null entry", `[null]`, "moves[0] must be an object"},
	}
	for _, tc := range cases {
		_, err := parseMoves(movesBody(t, tc.moves))
		var answer *httpx.Error
		if !errors.As(err, &answer) || answer.Status != http.StatusUnprocessableEntity || !strings.HasPrefix(answer.Detail, tc.want) {
			t.Errorf("%s: want a 422 starting %q, got %v", tc.name, tc.want, err)
		}
	}
	if _, err := parseMoves(fields{}); err == nil || err.Error() != "moves: field required" {
		t.Errorf("no moves: want moves: field required, got %v", err)
	}
}

func TestInMoveKeepsStatus(t *testing.T) {
	err := inMove(3, httpx.Forbidden("only the campaign's DMs can move it"))
	var answer *httpx.Error
	if !errors.As(err, &answer) || answer.Status != http.StatusForbidden || answer.Detail != "moves[3]: only the campaign's DMs can move it" {
		t.Errorf("a 403 stays a 403, named: got %v", err)
	}
	plain := errors.New("connection reset")
	if inMove(0, plain) != plain {
		t.Error("an error that isn't an answer is passed on as it is")
	}
}
