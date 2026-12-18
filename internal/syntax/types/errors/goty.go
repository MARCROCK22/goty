package errors

// The codes of the errors that only goty's syntax can have.
const (
	// NonExhaustiveMatch occurs when a match expression has no arm for some
	// value.
	NonExhaustiveMatch Code = 1000 + iota

	// UnreachableArm occurs when the previous arms of a match expression have
	// all the values.
	UnreachableArm

	// InvalidPattern occurs when a pattern of a match expression is not one of
	// those that it can have.
	InvalidPattern

	// InvalidMatchArm occurs when an arm of a match expression does not give
	// the value that it has to.
	InvalidMatchArm
)

var gotyCodes = map[Code]string{
	NonExhaustiveMatch: "NonExhaustiveMatch",
	UnreachableArm:     "UnreachableArm",
	InvalidPattern:     "InvalidPattern",
	InvalidMatchArm:    "InvalidMatchArm",
}

// Name returns the name of the code.
func (c Code) Name() string {
	if name, ok := gotyCodes[c]; ok {
		return name
	}
	return c.String()
}
