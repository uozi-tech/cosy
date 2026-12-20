//go:build yaml_settings && !toml_settings && !json_settings

package settings

import (
	"bytes"

	"github.com/elliotchance/orderedmap/v3"
	"go.yaml.in/yaml/v4"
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
	// the layout of v3, which existing files have
	dumper, err := yaml.NewDumper(&buf, yaml.WithV3Defaults(), yaml.WithIndent(2), yaml.WithLineWidth(-1))
	if err != nil {
		return nil, err
	}
	if err = dumper.Dump(configToSave); err != nil {
		return nil, err
	}
	err = dumper.Close()
	return buf.Bytes(), err
}
