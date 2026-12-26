// Package guard makes the exact shipped scanner available to the Go reviewer.
package guard

import _ "embed"

//go:embed RPBox_Addon/ItemGuardLua.lua
var Lua string

//go:embed RPBox_Addon/ItemGuardScan.lua
var Scan string

//go:embed RPBox_Addon/ItemCanonical.lua
var Canonical string
