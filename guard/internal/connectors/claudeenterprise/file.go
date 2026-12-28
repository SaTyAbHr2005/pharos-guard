package claudeenterprise

import (
	"bytes"
	"encoding/base64"
	"encoding/json/jsontext"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxFileName = 8192 // the longest that a message can hold

var (
	fileFields    = []string{"file_name", "media_type", "sensitivity_labels", "content"}
	labelFields   = []string{"type", "labels"}
	contentFields = []string{"type", "data"}
)

// fileOf reads a file that somebody wants to upload.
func fileOf(value jsontext.Value) (Part, error) {
	if value.Kind() != '{' {
		return Part{}, ErrMissing
	}
	var f [4]jsontext.Value
	var content [2]jsontext.Value
	if err := fields(value, fileFields, f[:]); err != nil {
		return Part{}, err
	}
	if err := fields(f[3], contentFields, content[:]); err != nil {
		return Part{}, err
	}
	name := text(f[0])
	part := Part{Role: "user", Kind: "file", FileName: fileName(name)}
	var err error
	if part.Label, part.LabelIDs, err = labelOf(f[2]); err != nil {
		return Part{}, err
	}
	if text(content[0]) == "base64" && saysText(text(f[1]), name) {
		part.Text = plainText(content[1])
	}
	part.Hash = newSummer().sum(append([]string{part.Role, part.Kind, name, part.Text, part.Label}, part.LabelIDs...)...)
	return part, nil
}

// labelOf returns what the vendor found out about the sensitivity label.
func labelOf(value jsontext.Value) (string, []string, error) {
	var f [2]jsontext.Value
	if err := fields(value, labelFields, f[:]); err != nil {
		return "", nil, err
	}
	switch text(f[0]) {
	case "not_applicable":
		return "not_applicable", nil, nil
	case "found":
		if f[1].Kind() != '[' {
			return "unread", nil, nil
		}
	default: // unreadable, not_checked and everything new
		return "unread", nil, nil
	}
	var ids []string
	count, r := 0, newReader(f[1])
	err := r.list(func() error {
		count++
		one, err := r.value()
		if err != nil {
			return err
		}
		var id [1]jsontext.Value
		if err := fields(one, []string{"label_id"}, id[:]); err != nil {
			return err
		}
		if id := strings.ToLower(text(id[0])); id != "" {
			ids = append(ids, id)
		}
		return nil
	})
	switch {
	case err != nil:
		return "", nil, err
	case count == 0:
		return "", nil, nil
	case len(ids) == 0:
		return "unread", nil, nil
	}
	return "found", ids, nil
}

// fileName cuts a name that is too long for a message. Its end says what it is.
func fileName(name string) string {
	return strings.ToValidUTF8(name[max(0, len(name)-maxFileName):], "")
}

var (
	textMedia = []string{
		"application/json", "application/xml", "application/yaml", "application/x-yaml", "application/toml", "application/csv", "application/sql",
		"application/javascript", "application/x-javascript", "application/typescript", "application/x-sh", "application/x-ndjson", "application/jsonl",
		"application/rtf", "message/rfc822",
	}
	textEndings = []string{
		".txt", ".text", ".md", ".markdown", ".rst", ".log", ".csv", ".tsv", ".json", ".jsonl", ".ndjson", ".xml", ".html", ".htm", ".svg", ".css",
		".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".properties", ".env", ".sql", ".eml", ".vcf", ".ics", ".tex", ".rtf", ".diff", ".patch",
		".py", ".ipynb", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".vue", ".java", ".kt", ".scala", ".go", ".rs", ".rb", ".php", ".pl", ".r", ".lua",
		".swift", ".c", ".h", ".cc", ".cpp", ".hpp", ".cs", ".m", ".sh", ".bash", ".zsh", ".ps1", ".psm1", ".bat", ".cmd", ".tf", ".gradle", ".pem", ".key",
	}
)

// saysText says whether the type or the name of a file means a text.
func saysText(media, name string) bool {
	media, _, _ = strings.Cut(strings.ToLower(media), ";")
	media = strings.TrimSpace(media)
	return strings.HasPrefix(media, "text/") || strings.HasSuffix(media, "+json") || strings.HasSuffix(media, "+xml") || strings.HasSuffix(media, "+yaml") ||
		slices.Contains(textMedia, media) || slices.Contains(textEndings, strings.ToLower(path.Ext(name)))
}

// plainText decodes a file. Its size is limited by the size of the request. It
// returns "" for everything but UTF-8 without control characters.
func plainText(data jsontext.Value) string {
	if data.Kind() != '"' {
		return ""
	}
	encoded := []byte(data[1 : len(data)-1])
	if bytes.IndexByte(encoded, '\\') >= 0 { // some programs write a slash as \/
		encoded = unquote(make([]byte, 0, len(data)), data)
	}
	decoded := make([]byte, base64.StdEncoding.DecodedLen(len(encoded)))
	n, err := base64.StdEncoding.Decode(decoded, encoded)
	if err != nil || !utf8.Valid(decoded[:n]) || bytes.ContainsFunc(decoded[:n], func(r rune) bool {
		return unicode.IsControl(r) && !strings.ContainsRune("\t\n\r\f", r)
	}) {
		return ""
	}
	return asText(decoded[:n])
}
