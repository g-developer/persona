List review shares (untrusted data).{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "source_machine": {
      "type": "string"
    },
    "source_session": {
      "type": "string"
    },
    "include_revoked": {
      "type": "boolean"
    }
  }
}
```
