package errdef

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// project writes the given files, by path, and returns the options to generate
// the documentation of that project with.
func project(t *testing.T, docType string, files map[string]string) options {
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, "src", name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
	}
	return options{
		projectFolder: filepath.Join(root, "src"),
		docType:       docType,
		outDir:        filepath.Join(root, "docs", "errors"),
		wrapper:       "$gettext",
		trailingComma: true,
	}
}

func output(t *testing.T, opts options, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(opts.outDir, name))
	require.NoError(t, err)
	return string(content)
}

const header = "package user\n\nimport \"github.com/uozi-tech/cosy\"\n\n"

func TestGenerate(t *testing.T) {
	files := map[string]string{
		"user/errors.go": header + `
const ErrCodeSingle = 4001

const (
	ErrCodeInt int32 = 4002
	ErrCodeIota = 4010 + iota
)

var (
	e = cosy.NewErrorScope("User Auth")

	ErrA = e.New(ErrCodeSingle, "token is empty")
	ErrB = e.New(-4002, "it's \"quoted\"")
	ErrC = e.New(ErrCodeInt,
		"on two lines")
	ErrD = e.New(ErrCodeIota, "joined " +
		"message")
	ErrE = e.New(codeOfAnotherFile, ` + "`raw \\ string`" + `)
	ErrF = e.NewWithParams(4006, "user {0} not found", "1")
	ErrG = cosy.WithHTTPStatus(e.New(4007, "nested"), 404)
	// ErrH = e.New(4008, "commented out")
)
`,
		"user/codes.go": "package user\n\nconst codeOfAnotherFile = 4005\n",
		"user/more.go":  header + "var ErrI = e.New(4009, \"in another file\")\n\nvar ErrJ = cosy.NewErrorScope(\"User Auth\").\n\tNew(4010, \"without a variable\")\n",
		// errors made up in tests are not those of the application
		"user/errors_test.go": header + "var ErrK = e.New(4001, \"test\")\n\nvar other = cosy.NewErrorScope(\"test\")\n",
		// not our business: it does not define a scope
		"broken/broken.go": "package broken\n\nfunc {\n",
		"ignored/x.go":     header + `var e = cosy.NewErrorScope("ignored")`,
	}

	t.Run("md", func(t *testing.T) {
		opts := project(t, "md", files)
		opts.ignoreDirs = []string{"ignored"}
		require.NoError(t, generate(opts))
		assert.Equal(t, `# User Auth

| Error Code | Error Message |
| --- | --- |
| 4001 | Token is empty |
| -4002 | It's "quoted" |
| 4002 | On two lines |
| 4011 | Joined message |
| 4005 | Raw \ string |
| 4006 | User {0} not found |
| 4007 | Nested |
| 4009 | In another file |
| 4010 | Without a variable |
`, output(t, opts, "user_auth.md"))
		assert.NoFileExists(t, filepath.Join(opts.outDir, "ignored.md"))
		assert.NoFileExists(t, filepath.Join(opts.outDir, "test.md"))
	})

	entries := `
  4001: () => $gettext('Token is empty'),
  '-4002': () => $gettext('It\'s \"quoted\"'),
  4002: () => $gettext('On two lines'),
  4011: () => $gettext('Joined message'),
  4005: () => $gettext('Raw \\ string'),
  4006: () => $gettext('User {0} not found'),
  4007: () => $gettext('Nested'),
  4009: () => $gettext('In another file'),
  4010: () => $gettext('Without a variable')`
	t.Run("ts", func(t *testing.T) {
		opts := project(t, " TS", files)
		require.NoError(t, generate(opts))
		assert.Equal(t, "export default {"+entries+",\n}\n", output(t, opts, "user_auth.ts"))
	})
	t.Run("js", func(t *testing.T) {
		opts := project(t, "js", files)
		opts.trailingComma = false
		require.NoError(t, generate(opts))
		assert.Equal(t, "module.exports = {"+entries+"\n}\n", output(t, opts, "user_auth.js"))
	})
}

// The name of a scope is the name of its file, but not a path.
func TestGenerateStaysInOutputDir(t *testing.T) {
	opts := project(t, "md", map[string]string{"user/errors.go": header + `
var (
	up      = cosy.NewErrorScope("../../escaped")
	windows = cosy.NewErrorScope("..\\escaped")
	sub     = cosy.NewErrorScope("sub/dir")
	e       = cosy.NewErrorScope("user")
)
`})
	err := generate(opts)
	assert.ErrorContains(t, err, `"../../escaped"`)
	assert.ErrorContains(t, err, `"..\\escaped"`)
	assert.ErrorContains(t, err, `"sub/dir"`)

	var written []string
	root := filepath.Dir(filepath.Dir(opts.outDir))
	for _, pattern := range []string{"*.md", "*/*.md", "*/*/*.md", "*/*/*/*.md"} {
		matches, err := filepath.Glob(filepath.Join(root, pattern))
		require.NoError(t, err)
		written = append(written, matches...)
	}
	assert.Equal(t, []string{filepath.Join(opts.outDir, "user.md")}, written)
}

// What cannot be read is an error, and does not keep the rest from being written.
func TestGenerateErrors(t *testing.T) {
	opts := project(t, "md", map[string]string{
		"broken/errors.go": "package broken\n\nvar e = cosy.NewErrorScope(\"broken\"\n",
		"user/errors.go": header + `
import "example.com/codes"

var (
	e    = cosy.NewErrorScope("user")
	ErrA = e.New(codes.NotFound, "imported code")
	ErrB = e.New(missing, "unknown code")
	ErrC = e.New(1<<40, "too large")
	ErrD = e.New(4001, "fine")
)
`,
	})
	err := generate(opts)
	assert.ErrorContains(t, err, filepath.Join("broken", "errors.go"))
	for _, position := range []string{"errors.go:10:15", "errors.go:11:15", "errors.go:12:15"} {
		assert.ErrorContains(t, err, position+": the error code has to be")
	}
	assert.Contains(t, output(t, opts, "user.md"), "| 4001 | Fine |")

	opts.docType = "pdf"
	assert.ErrorContains(t, generate(opts), "invalid type")

	opts = project(t, "md", map[string]string{"user/errors.go": header + `var e = cosy.NewErrorScope("user")`})
	require.NoError(t, os.MkdirAll(filepath.Join(opts.outDir, "user.md"), 0o755))
	assert.Error(t, generate(opts), "the file cannot be written")
}

// Errors made up at run time have no documentation, and that is fine.
func TestGenerateSkipsRunTimeErrors(t *testing.T) {
	opts := project(t, "md", map[string]string{"user/errors.go": header + `
import "example.com/remote"

var (
	e    = cosy.NewErrorScope("user")
	ErrA = e.New(4001, "key type {0} is invalid")
)

func invalid(keyType string) error { return e.NewWithParams(4001, ErrA.Error(), keyType) }
func convert(err *remote.Error) error { return e.New(int32(err.Code), "remote") }
func create(code int32) error { return e.New(code, "any") }

type generator struct{}
func (generator) New(int32, string) error { return nil }
func other(e generator) error { return e.New(1, "not a cosy error") }
`})
	require.NoError(t, generate(opts))
	assert.Equal(t, `# user

| Error Code | Error Message |
| --- | --- |
| 4001 | Key type {0} is invalid |
`, output(t, opts, "user.md"))
}

func TestGenerateImportAlias(t *testing.T) {
	opts := project(t, "md", map[string]string{"user/errors.go": `package user

import framework "github.com/uozi-tech/cosy"

var e = framework.NewErrorScope("user")
var ErrA = e.New(4001, "a|b\nc")
`})
	require.NoError(t, generate(opts))
	assert.Contains(t, output(t, opts, "user.md"), `| 4001 | A\|b<br>c |`)
}
