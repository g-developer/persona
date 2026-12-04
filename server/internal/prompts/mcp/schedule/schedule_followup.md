Wake later with `prompt` (`new_conversation: true` opens own chat). Wakes reset message hops <=1/10m. `at`: RFC3339 or 30m/2h/1d. Repeat: `every` (5m-7d, once, never chain) or 5-field `cron` in user's zone (>=5m; @hourly/@daily/@weekly/@monthly/@yearly; 0/7=Sun, day OR; check next runs). `until`: never a bare clock time.

Inherits Main launcher/model/effort (overrides need own chat); keeps user's permission mode. `fresh_each_run: true` starts a new chat per run with state note.

For recurring supervised to-do work, pass `todo_id` (omit keeps, "" clears; one-offs refuse). From run 2, progress means new Agent answers/tool calls (not waits/repeats), criterion changes, or reports; long stalls ask Change approach / Keep waiting even with `push: asked`. Recurring edits/creates (`every`/`cron`/promoting one-off) run directly only if owner explicitly asked this turn (`user_requested: true`, server-verified); otherwise phone confirmation card (75s wait, stays pending). One-offs need no card.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["prompt"],
  "properties": {
    "todo_id": { "type": "string" },
    "fresh_each_run": { "type": "boolean" },
    "user_requested": {
      "type": "boolean",
      "description": "owner explicitly asked this turn; server-verified"
    },
    "at": {
      "type": "string",
      "description": "when; with every, first run"
    },
    "every": {
      "type": "string",
      "description": "repeat interval, e.g. 30m"
    },
    "cron": {
      "type": "string",
      "description": "5-field cron, e.g. */30 9-18 * * 1-5"
    },
    "prompt": {
      "type": "string",
      "description": "self-contained prompt"
    },
    "title": {
      "type": "string",
      "description": "short app label"
    },
    "new_conversation": { "type": "boolean" },
    "wake_on": {
      "type": "object",
      "description": "one-off: wake on reply, else at",
      "required": ["source", "chat"],
      "properties": {
        "source": { "type": "string", "enum": ["larkx", "larkcli"] },
        "chat": { "type": "string" },
        "thread": { "type": "string", "description": "larkcli topic id" },
        "from": {
          "type": "array",
          "items": { "type": "string" },
          "description": "user ids/names (required in groups)"
        }
      }
    },
    "push": {
      "type": "string",
      "enum": ["every", "asked"],
      "description": "asked (default recurring): notify_user only; every (default one-off): push each run; omit keeps"
    },
    "inbox": {
      "type": "string",
      "enum": ["off", "worthy", "every"],
      "description": "off (default), worthy (inbox_post), every; omit keeps"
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
    "until": {
      "type": ["string", "null"],
      "description": "end (RFC3339 or 30m/2h/1d); null clears; one-off ignores"
    },
    "tier": { "type": "string", "description": "chat profile tier; replaces launcher/model/effort" },
    "launcher": {
      "type": "string",
      "description": "own launcher; \"\"=Main, omit=keep"
    },
    "model": {
      "type": "string",
      "description": "model id; \"\"=default, omit=keep"
    },
    "effort": {
      "type": "string",
      "enum": ["low", "medium", "high", "xhigh", "max"],
      "description": "thinking effort; \"\"=clear, omit=keep"
    }
  }
}
```
