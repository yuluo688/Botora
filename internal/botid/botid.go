// Package botid defines identifiers shared by storage and bounded file paths.
package botid

import (
	"strconv"
	"strings"
)

const Limit = 32

func Of(n int) string { return "b" + strconv.Itoa(n) }

func Valid(id string) bool {
	if len(id) < 2 || len(id) > 3 || !strings.HasPrefix(id, "b") {
		return false
	}
	n, err := strconv.Atoi(id[1:])
	return err == nil && n > 0 && n <= Limit && id == Of(n)
}
