package errdef

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/uozi-tech/cosy"
)

// options are the command line flags of Generate
type options struct {
	projectFolder string
	docType       string
	outDir        string
	wrapper       string
	trailingComma bool
	ignoreDirs    []string
}

// Generate writes the documentation of the errors defined in a project, as told
// by the command line flags. It ends the process with a non-zero status if
// anything could not be read or written.
func Generate() {
	var (
		opts       options
		ignoreDirs string
	)

	flag.StringVar(&opts.projectFolder, "project", "", "Project folder path (required)")
	flag.StringVar(&opts.docType, "type", "", "Documentation type: md|ts|js (required)")
	flag.StringVar(&opts.outDir, "output", "", "Output directory (required)")
	flag.StringVar(&opts.wrapper, "wrapper", "$gettext", "Wrapper function name")
	flag.BoolVar(&opts.trailingComma, "trailing-comma", true, "Add trailing comma in output")
	flag.StringVar(&ignoreDirs, "ignore-dirs", "", "Comma-separated directories to ignore")
	flag.Parse()

	// Validate required flags
	if opts.projectFolder == "" || opts.docType == "" || opts.outDir == "" {
		log.Fatal("Missing required flags: -project, -type, -output")
	}

	// Process ignore directories
	if ignoreDirs != "" {
		opts.ignoreDirs = strings.Split(ignoreDirs, ",")
	}

	if err := generate(opts); err != nil {
		log.Fatalf("[Error] %v\n", err)
	}
}

// generate writes one file per scope. An error about one definition or scope
// does not keep the others from being written.
func generate(opts options) error {
	docType := strings.ToLower(strings.TrimSpace(opts.docType))
	var render func(scope string, errInfos []cosy.Error) string
	switch docType {
	case "md":
		render = renderMarkdown
	case "ts":
		render = func(_ string, errInfos []cosy.Error) string {
			return renderScript("export default {", errInfos, opts.wrapper, opts.trailingComma)
		}
	case "js":
		render = func(_ string, errInfos []cosy.Error) string {
			return renderScript("module.exports = {", errInfos, opts.wrapper, opts.trailingComma)
		}
	default:
		return fmt.Errorf("invalid type: %s. Must be one of: md, ts, js", docType)
	}

	scopes, err := parseProject(opts.projectFolder, opts.ignoreDirs)
	errs := []error{err}

	// If no scope information is found, prompt and exit
	if len(scopes) == 0 {
		log.Println("No cosy.NewErrorScope(...) definitions or related error information found.")
		return err
	}

	// Create output directory
	if err := os.MkdirAll(opts.outDir, 0755); err != nil {
		return errors.Join(append(errs, err)...)
	}

	// Generate documents for each scope
	for _, scope := range slices.Sorted(maps.Keys(scopes)) {
		name := fmt.Sprintf("%s.%s", strings.ToLower(strings.ReplaceAll(scope, " ", "_")), docType)
		// The name comes from the source code of the project, which must not
		// decide where files are written
		if !filepath.IsLocal(name) || strings.ContainsAny(name, `/\`) {
			errs = append(errs, fmt.Errorf("scope %q cannot be used as a file name", scope))
			continue
		}

		outFile := filepath.Join(opts.outDir, name)
		if err := os.WriteFile(outFile, []byte(render(scope, scopes[scope])), 0644); err != nil {
			errs = append(errs, err)
			continue
		}
		log.Printf("[Generated] %s %s\n", docType, outFile)
	}
	return errors.Join(errs...)
}

// capitalizeFirst capitalizes the first letter of a string
func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	// Use runes to properly handle Unicode characters (including Chinese)
	runes := []rune(s)
	if len(runes) == 0 {
		return s
	}
	// Capitalize the first rune
	runes[0] = []rune(strings.ToUpper(string(runes[0])))[0]
	return string(runes)
}

var escapeMarkdown = strings.NewReplacer("|", `\|`, "\r", "", "\n", "<br>")

// renderMarkdown renders the Markdown error code documentation for a single scope
func renderMarkdown(scope string, errInfos []cosy.Error) string {
	var sb strings.Builder

	// Write scope title and table header
	fmt.Fprintf(&sb, "# %s\n\n", scope)
	sb.WriteString("| Error Code | Error Message |\n")
	sb.WriteString("| --- | --- |\n")

	// Write each error message
	for _, e := range errInfos {
		fmt.Fprintf(&sb, "| %d | %s |\n", e.Code, escapeMarkdown.Replace(capitalizeFirst(e.Message)))
	}
	return sb.String()
}

// escapeScript escapes a message for a JavaScript/TypeScript string
var escapeScript = strings.NewReplacer(`\`, `\\`, "'", `\'`, `"`, `\"`, "\n", `\n`, "\r", `\r`)

// renderScript renders the error codes as a JavaScript/TypeScript object that
// begins with the given line
func renderScript(begin string, errInfos []cosy.Error, wrapper string, trailingComma bool) string {
	var sb strings.Builder
	sb.WriteString(begin + "\n")

	// Write each error message
	for i, e := range errInfos {
		codeStr := fmt.Sprintf("%d", e.Code)
		if e.Code < 0 {
			codeStr = fmt.Sprintf("'%d'", e.Code)
		}
		fmt.Fprintf(&sb, "  %s: () => %s('%s')", codeStr, wrapper, escapeScript.Replace(capitalizeFirst(e.Message)))

		// Add comma if it's not the last item or if trailingComma is true
		if i < len(errInfos)-1 || trailingComma {
			sb.WriteString(",")
		}
		sb.WriteString("\n")
	}

	// Write closing brace
	sb.WriteString("}\n")
	return sb.String()
}
