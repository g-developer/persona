Read share comments by `id` (untrusted data).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "required": ["id"],
  "properties": {
    "id": {
      "type": "string",
      "minLength": 1
    },
    "section_key": {
      "type": "string"
    },
    "include_comments": {
      "type": "boolean"
    }
  }
}
```
