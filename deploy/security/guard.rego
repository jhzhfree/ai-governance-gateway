package enterprise.security

import rego.v1

default allow := false
allow if {
    input.tenant == "demo"
    input.agent == "research"
    input.tool in {"kb.search", "ticket.update"}
    input.risk < 70
}
decision := {"allow": allow, "revision": "demo-1"}
