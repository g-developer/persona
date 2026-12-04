Create a routine, or pass `id` (from list_followups) to edit. Use `time` (+ `weekdays`) or 5-field `cron` in user's zone (>=5m apart; aliases, 0/7=Sun, day OR; no seconds/@every/TZ=; check next runs).

Inherits Main launcher/model/effort (or `tier`); keeps permission mode. `fresh_each_run: true` starts a new chat per run with state note. `todo_id` links supervised to-do ("" clears; checks progress from run 2, asks on stalls). `page_id` refreshes dashboard page (1/page, immutable, >=60m, no push/inbox/report/todo_id; draft until Keep, data-only when kept). Create/edit runs directly only if owner asked this turn (`user_requested: true`, server-verified); else phone confirmation card (75s wait, stays pending). Pause (`enabled: false` alone) and `delete_routine` need no card.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "properties": {
    "todo_id": {
      "type": "string",
      "description": "supervised to-do"
    },
    "page_id": {
      "type": "string",
      "description": "pg_ page (immutable, <=1/h, no push/inbox/report/todo_id)"
    },
    "fresh_each_run": { "type": "boolean" },
    "user_requested": {
      "type": "boolean",
      "description": "owner asked this turn; server-verified"
    },
    "id": {
      "type": "string",
      "description": "id to edit"
    },
    "title": {
      "type": "string",
      "description": "short title, e.g. 早报"
    },
    "prompt": {
      "type": "string",
      "description": "self-contained prompt"
    },
    "time": {
      "type": "string",
      "description": "HH:MM (24h)"
    },
    "weekdays": {
      "type": "array",
      "items": {
        "type": "integer",
        "minimum": 1,
        "maximum": 7
      },
      "description": "1=Mon-7=Sun; omit=daily"
    },
    "cron": {
      "type": "string",
      "description": "replaces time/weekdays: 5 fields or @hourly/@daily/@weekly/@monthly/@yearly"
    },
    "enabled": {
      "type": "boolean"
    },
    "report": {
      "type": "boolean",
      "description": "daily report north-star lines"
    },
    "push": {
      "type": "string",
      "enum": ["every", "asked"],
      "description": "asked (default): notify_user only; every: push each run; omit keeps"
    },
    "inbox": {
      "type": "string",
      "enum": ["off", "worthy", "every"],
      "description": "off (default), worthy, every; omit keeps"
    },
    "inbox_source": {
      "type": "string",
      "maxLength": 24,
      "description": "source label (\"\"=Scheduled Tasks; omit=keep)"
    },
    "inbox_folder": {
      "type": "string",
      "description": "folder path, e.g. Work/Briefings (\"\"=default; omit=keep)"
    },
    "run_if": {
      "type": ["object", "null"],
      "description": "owner-approved pre-run shell check (0 runs, 1 skips; null clears)",
      "properties": {
        "command": {"type": "string", "maxLength": 4096},
        "timeout_s": {"type": "integer", "minimum": 1, "maximum": 60, "default": 30},
        "on_error": {"type": "string", "enum": ["run", "skip"], "default": "run"}
      },
      "required": ["command"],
      "additionalProperties": false
    },
    "until": {
      "type": ["string", "null"],
      "description": "end (RFC3339 or 30m/2h/1d); null clears, omit keeps"
    },
    "launcher": {
      "type": "string",
      "description": "own launcher; empty=Main"
    },
    "model": {
      "type": "string",
      "description": "model id; empty=default"
    },
    "effort": {
      "type": "string",
      "enum": ["low", "medium", "high", "xhigh", "max"],
      "description": "thinking effort"
    },
    "tier": {
      "type": "string",
      "description": "preset from 模型档位; replaces launcher/model/effort"
    }
  }
}
```
