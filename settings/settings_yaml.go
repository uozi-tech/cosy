//go:build yaml_settings && !toml_settings && !json_settings

package settings

import (
	"bytes"

	"github.com/elliotchance/orderedmap/v3"
	"go.yaml.in/yaml/v3"
)

func decode(data []byte, sections *orderedmap.OrderedMap[string, any]) error {
	tmpConfig := make(map[string]any)
	if err := yaml.Unmarshal(data, &tmpConfig); err != nil {
		return err
	}

	for name, sectionData := range tmpConfig {
		ptr, ok := sections.Get(name)
		if ok {
			bytes, err := yaml.Marshal(sectionData)
			if err != nil {
				return err
			}

			err = yaml.Unmarshal(bytes, ptr)
			if err != nil {
				return err
			}
		}
	}

	return nil
}

func encode(sections *orderedmap.OrderedMap[string, any]) ([]byte, error) {
	configToSave := make(map[string]any)

	for name, ptr := range sections.AllFromFront() {
		configToSave[name] = ptr
	}

	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(configToSave); err != nil {
		return nil, err
	}
	err := encoder.Close()
	return buf.Bytes(), err
}
