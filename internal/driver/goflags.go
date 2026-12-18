package driver

import (
	"bytes"
	"os"
	"path/filepath"
)

// readGOFLAGS returns the flags in the GOFLAGS setting, from the environment
// or from the file where `go env -w` saves it. It returns none if go would
// not accept the setting: go reports that itself. It does not read
// GOROOT/go.env, which go also does but nothing sets GOFLAGS in.
func readGOFLAGS() []string {
	value := os.Getenv("GOFLAGS")
	if value == "" {
		value = goEnvFile("GOFLAGS")
	}
	flags, err := splitQuoted(value)
	if err != nil {
		return nil
	}
	return flags
}

// goEnvFile returns the value of name in go's configuration file, or "".
func goEnvFile(name string) string {
	path := goEnvPath()
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var value string
	for line := range bytes.Lines(data) {
		if v, ok := bytes.CutPrefix(line, []byte(name+"=")); ok {
			value = string(bytes.TrimSuffix(v, []byte("\n")))
		}
	}
	return value
}

// goEnvPath returns the path of go's configuration file, or "" if there is
// none.
func goEnvPath() string {
	path := os.Getenv("GOENV")
	if path == "off" {
		return ""
	}
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return ""
		}
		path = filepath.Join(dir, "go", "env")
	}
	return path
}

// goflagsValue returns the value of the last flag called name that has one,
// or "".
func goflagsValue(flags []string, name string) string {
	value := ""
	for _, f := range flags {
		if n, v, hasVal, ok := splitFlag(f); ok && n == name && hasVal {
			value = v
		}
	}
	return value
}

// goflagsCover reports whether flags turn coverage on.
func goflagsCover(flags []string) bool {
	for _, f := range flags {
		if name, _, _, ok := splitFlag(f); ok && coverFlags[name] {
			return true
		}
	}
	return false
}
