package image

import (
	_ "embed"
	"encoding/json"
	"net/http"
)

const (
	imageSchemaPath     = Path + "/schemas/image"
	imageListSchemaPath = Path + "/schemas/images"
)

var (
	//go:embed schemas/image.json
	imageSchemaDocument []byte
	//go:embed schemas/member.json
	memberSchemaDocument []byte

	imageSchema          = decodeSchema(imageSchemaDocument)
	memberSchema         = decodeSchema(memberSchemaDocument)
	imageCoreProperties  = coreProperties(imageSchema)
	imageListSchema      = listSchema("images", imageSchema, "first", "next")
	memberListSchema     = listSchema("members", memberSchema)
	schemaStringProperty = map[string]any{"type": "string"}
)

func decodeSchema(document []byte) map[string]any {
	var schema map[string]any
	if err := json.Unmarshal(document, &schema); err != nil {
		panic(err)
	}
	return schema
}

func coreProperties(schema map[string]any) map[string]bool {
	core := map[string]bool{}
	for name, property := range schema["properties"].(map[string]any) {
		if base, ok := property.(map[string]any)["is_base"].(bool); !ok || base {
			core[name] = true
		}
	}
	return core
}

func listSchema(name string, item map[string]any, links ...string) map[string]any {
	properties := map[string]any{
		name:     map[string]any{"type": "array", "items": item},
		"schema": schemaStringProperty,
	}
	var described []map[string]string
	for _, link := range links {
		properties[link] = schemaStringProperty
		described = append(described, map[string]string{"rel": link, "href": "{" + link + "}"})
	}
	described = append(described, map[string]string{"rel": "describedby", "href": "{schema}"})
	return map[string]any{"name": name, "properties": properties, "links": described}
}

func showSchema(schema map[string]any) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, _ *http.Request, _ string) {
		writeJSON(w, http.StatusOK, schema)
	}
}
