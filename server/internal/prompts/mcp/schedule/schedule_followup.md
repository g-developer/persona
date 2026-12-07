Wake later with `prompt` (`new_conversation: true` opens own chat); reset hops <=1/10m. `at`: RFC3339/30m/2h/1d. Repeat: `every` (5m-7d, once, no chain) or 5-field `cron` in user zone (>=5m; @hourly/@daily/@weekly/@monthly/@yearly; 0/7=Sun, day OR; check next runs). `until`: no bare clock.

Inherits Main launcher/model/effort (override needs own chat), keeps permission mode. `fresh_each_run: true` uses new chat + state note per run.

Recurring supervised to-do: pass `todo_id` (omit=keep, ""=clear; one-off refuses). Run 2+ progress: new Agent answers/tool calls (not waits/repeats), criterion changes, reports; long stalls ask Change approach/Keep waiting even with `push: asked`; `stall_policy: keep_waiting` holds ask+signal while `waiting_kind` is `external`, <=72h. Recurring (`every`/`cron`/promote one-off) runs directly only if owner explicitly asked this turn (`user_requested: true`, server-verified); else phone confirmation card (75s wait, stays pending). One-offs need no card.{{template "shared/mcp_language" .}}

```json
{
  "type": "object",
  "required": ["prompt"],
  "properties": {
    "todo_id": { "type": "string" },
    "stall_policy": {
      "type": "string",
      "enum": ["ask", "keep_waiting"],
      "description": "needs todo_id; omit=keep, new todo_id resets"
    },
    "fresh_each_run": { "type": "boolean" },
    "user_requested": {
      "type": "boolean",
      "description": "owner asked this turn; server-verified"
    },
    "at": {
      "type": "string",
      "description": "when; with every: first run"
    },
    "every": {
      "type": "string",
      "description": "interval e.g. 30m"
    },
    "cron": {
      "type": "string",
      "description": "5-field cron e.g. */30 9-18 * * 1-5"
    },
    "prompt": {
      "type": "string"
    },
    "title": {
      "type": "string",
      "description": "app label"
    },
    "new_conversation": { "type": "boolean" },
    "wake_on": {
      "type": "object",
      "description": "one-off: wake on reply, else at",
      "required": ["source", "chat"],
      "properties": {
        "source": { "type": "string", "enum": ["larkx", "larkcli"] },
        "chat": { "type": "string" },
        "thread": { "type": "string", "description": "larkcli topic" },
        "from": {
          "type": "array",
          "items": { "type": "string" },
          "description": "user ids/names (group req)"
        }
      }
    },
    "push": {
      "type": "string",
      "enum": ["every", "asked"],
      "description": "asked (new repeat default)=notify_user only; every (new one-off default)=each run; omit=keep"
    },
    "inbox": {
      "type": "string",
      "enum": ["off", "worthy", "every"],
      "description": "off (default), worthy (inbox_post), every; omit=keep"
    },
    "inbox_source": {
      "type": "string",
      "maxLength": 24,
      "description": "source (\"\"=Scheduled Tasks; omit=keep)"
    },
    "inbox_folder": {
      "type": "string",
      "description": "folder e.g. Work/Briefings (\"\"=default; omit=keep)"
    },
    "until": {
      "type": ["string", "null"],
      "description": "end (RFC3339/30m/2h/1d); null=clear; one-off ignores"
    },
    "tier": { "type": "string", "description": "replaces launcher/model/effort" },
    "launcher": {
      "type": "string",
      "description": "own; \"\"=Main, omit=keep"
    },
    "model": {
      "type": "string",
      "description": "\"\"=default, omit=keep"
    },
    "effort": {
      "type": "string",
      "enum": ["low", "medium", "high", "xhigh", "max"],
      "description": "\"\"=clear, omit=keep"
    }
  }
}
```
