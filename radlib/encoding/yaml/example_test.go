package yaml_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/encoding/yaml"
)

func Example() {
	doc := `
name: radlib
versions: [1.24, 1.25]
deps:
  - name: none
    optional: true
`
	var v struct {
		Name     string
		Versions []string
		Deps     []struct {
			Name     string
			Optional bool
		}
	}
	if err := yaml.Unmarshal([]byte(doc), &v); err != nil {
		panic(err)
	}
	fmt.Println(v.Name, v.Versions, v.Deps[0].Optional)

	out, _ := yaml.Marshal(map[string]any{"name": v.Name, "count": 2})
	fmt.Print(string(out))
	// Output:
	// radlib [1.24 1.25] true
	// count: 2
	// name: radlib
}

// Parse gives the node tree, with styles, comments and positions, for
// tools that edit YAML and keep its layout.
func ExampleParse() {
	docs, err := yaml.Parse([]byte("key: 'quoted' # note\n"))
	if err != nil {
		panic(err)
	}
	m := docs[0].Content[0]
	k, v := m.Content[0], m.Content[1]
	fmt.Println(m.Kind == yaml.MappingNode, k.Value, v.Value, v.Style == yaml.SingleQuotedStyle, v.Line)
	// Output: true key quoted true 1
}
