//go:build toml_settings && !yaml_settings && !json_settings

package settings

import (
	"bytes"

	"github.com/BurntSushi/toml"
	"github.com/elliotchance/orderedmap/v3"
)

func decode(data []byte, sections *orderedmap.OrderedMap[string, any]) error {
	// Create a map to temporarily hold the parsed data
	tmpConfig := make(map[string]any)
	if err := toml.Unmarshal(data, &tmpConfig); err != nil {
		return err
	}

	// Map each section to its corresponding struct
	for name, sectionData := range tmpConfig {
		ptr, ok := sections.Get(name)
		if ok {
			// Convert section data to TOML again
			bytes, err := toml.Marshal(sectionData)
			if err != nil {
				return err
			}

			// Unmarshal into the target struct
			err = toml.Unmarshal(bytes, ptr)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func encode(sections *orderedmap.OrderedMap[string, any]) ([]byte, error) {
	// Create a map to hold all sections for saving
	configToSave := make(map[string]any)

	for name, ptr := range sections.AllFromFront() {
		configToSave[name] = ptr
	}

	var buf bytes.Buffer
	err := toml.NewEncoder(&buf).Encode(configToSave)
	return buf.Bytes(), err
}
