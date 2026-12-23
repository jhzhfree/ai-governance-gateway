package enterprise.ticket

import rego.v1

default allow := false

allow if {
    input.tenant == "demo"
    input.application == "22222222-2222-2222-2222-222222222222"
    input.agent == "11111111-1111-1111-1111-111111111111"
    input.subject == "analyst"
    input.tool == "proxy:mcp:ticket"
    input.version == "1"
    input.resource == "desk"
    input.action == "write"
    input.risk >= 40
    input.risk < 70
}

decision := {"allow": allow, "revision": "ticket-1"}
