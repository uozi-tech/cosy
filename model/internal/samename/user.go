// Package samename holds a model that shares its short name with one of the
// model package, for the tests of that package.
package samename

type User struct {
	Nickname string `json:"nickname" cosy:"add:required"`
}
