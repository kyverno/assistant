"""Make a refused MCP tool call say why.

When an MCP server answers a tool call with a non-2xx status, the MCP SDK raises the opaque
"-32603 Server returned an error response" and drops the body. Hermes already records the last
4xx/5xx response per server (status, URL, body head) but only uses it for connect failures. This
adds it to the tool-call error too, so the model sees, for example, OpenShell's 403 with the
middleware's reason code instead of guessing. The build fails if the patched lines have moved.
"""
import sys

path = sys.argv[1]
src = open(path).read()

call = "        result = call_once()\n        return _record_call_outcome(server_name, result) if record_outcome else result\n"
fail = '        return tool_error(_sanitize_error(f"MCP call failed: {type(exc).__name__}: {_exc_str(exc)}"))\n'
for needle in (call, fail):
    if src.count(needle) != 1:
        sys.exit(f"patch-hermes-mcp-errors: expected one match in {path} for:\n{needle}")

src = src.replace(call, (
    "        rejection = getattr(server, \"_http_rejection\", None)\n"
    "        if isinstance(rejection, dict):\n"
    "            rejection.clear()  # only this call's rejection may explain its failure\n"
) + call)
src = src.replace(fail, (
    "        detail = _exc_str(exc)\n"
    "        rejection = getattr(server, \"_http_rejection\", None)\n"
    "        if isinstance(rejection, dict) and rejection.get(\"status\"):\n"
    "            detail += f\" (HTTP {rejection['status']}: {rejection.get('body') or 'no body'})\"\n"
    '        return tool_error(_sanitize_error(f"MCP call failed: {type(exc).__name__}: {detail}"))\n'
))
open(path, "w").write(src)
