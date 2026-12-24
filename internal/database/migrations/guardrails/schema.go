// Package guardrails contains migrations for the independent security service.
// Its database may be separate from the model gateway database.
package guardrails

import _ "embed"

//go:embed 003.sql
var BusinessReceipts string

//go:embed 004.sql
var RouteControls string

//go:embed 005.sql
var RouteLimits string

//go:embed 006.sql
var ContentRules string
