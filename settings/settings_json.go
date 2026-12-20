//go:build json_settings && !toml_settings && !yaml_settings

package settings

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"unicode"

	"github.com/elliotchance/orderedmap/v3"
)

func decode(data []byte, sections *orderedmap.OrderedMap[string, any]) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil
	}

	sectionMessages := make(map[string]json.RawMessage)
	if err := json.Unmarshal(data, &sectionMessages); err != nil {
		return err
	}

	for name, rawSectionMessage := range sectionMessages {
		ptr, ok := sections.Get(name)
		if !ok {
			continue
		}

		if err := decodeJSONSection(rawSectionMessage, ptr); err != nil {
			return err
		}
	}

	return nil
}

func encode(sections *orderedmap.OrderedMap[string, any]) ([]byte, error) {
	configToSave := make(map[string]any)

	for name, ptr := range sections.AllFromFront() {
		configToSave[name] = encodeJSONSection(ptr)
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(configToSave)
	return buf.Bytes(), err
}

func decodeJSONSection(rawSectionMessage json.RawMessage, ptr any) error {
	ptrValue := reflect.ValueOf(ptr)
	if ptrValue.Kind() != reflect.Pointer || ptrValue.IsNil() {
		return json.Unmarshal(rawSectionMessage, ptr)
	}

	sectionValue := ptrValue.Elem()
	if sectionValue.Kind() != reflect.Struct {
		return json.Unmarshal(rawSectionMessage, ptr)
	}

	if err := json.Unmarshal(rawSectionMessage, ptr); err != nil {
		return err
	}

	sectionFields := make(map[string]json.RawMessage)
	if err := json.Unmarshal(rawSectionMessage, &sectionFields); err != nil {
		return err
	}

	sectionType := sectionValue.Type()
	for fieldIndex := 0; fieldIndex < sectionType.NumField(); fieldIndex++ {
		structField := sectionType.Field(fieldIndex)
		fieldValue := sectionValue.Field(fieldIndex)

		if !structField.IsExported() || !fieldValue.CanAddr() || !fieldValue.CanSet() {
			continue
		}

		rawFieldMessage, ok := findJSONFieldMessage(structField, sectionFields)
		if !ok {
			continue
		}

		if err := json.Unmarshal(rawFieldMessage, fieldValue.Addr().Interface()); err != nil {
			return err
		}
	}

	return nil
}

func encodeJSONSection(ptr any) any {
	ptrValue := reflect.ValueOf(ptr)
	if ptrValue.Kind() != reflect.Pointer || ptrValue.IsNil() {
		return ptr
	}

	sectionValue := ptrValue.Elem()
	if sectionValue.Kind() != reflect.Struct {
		return ptr
	}

	sectionType := sectionValue.Type()
	encodedSection := make(map[string]any)

	for fieldIndex := 0; fieldIndex < sectionType.NumField(); fieldIndex++ {
		structField := sectionType.Field(fieldIndex)
		fieldValue := sectionValue.Field(fieldIndex)

		if !structField.IsExported() || !fieldValue.CanInterface() {
			continue
		}

		encodedSection[structField.Name] = fieldValue.Interface()
	}

	return encodedSection
}

func findJSONFieldMessage(structField reflect.StructField, sectionFields map[string]json.RawMessage) (json.RawMessage, bool) {
	candidateFieldNames := getJSONFieldNameCandidates(structField)

	for _, candidateFieldName := range candidateFieldNames {
		if rawFieldMessage, ok := sectionFields[candidateFieldName]; ok {
			return rawFieldMessage, true
		}
	}

	for sectionFieldName, rawFieldMessage := range sectionFields {
		for _, candidateFieldName := range candidateFieldNames {
			if normalizeJSONFieldName(sectionFieldName) == normalizeJSONFieldName(candidateFieldName) {
				return rawFieldMessage, true
			}
		}
	}

	return nil, false
}

func getJSONFieldNameCandidates(structField reflect.StructField) []string {
	candidateFieldNames := []string{structField.Name}

	jsonTagName := strings.Split(structField.Tag.Get("json"), ",")[0]
	if jsonTagName != "" && jsonTagName != "-" {
		candidateFieldNames = append(candidateFieldNames, jsonTagName)
	}

	return candidateFieldNames
}

func normalizeJSONFieldName(name string) string {
	var normalizedName strings.Builder

	for _, nameRune := range name {
		if !unicode.IsLetter(nameRune) && !unicode.IsDigit(nameRune) {
			continue
		}

		normalizedName.WriteRune(unicode.ToLower(nameRune))
	}

	return normalizedName.String()
}
