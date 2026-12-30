// Package prompts shares the prompt sources between the Go runtime and the C build.
package prompts

import _ "embed"

const DefaultIdentity = "You are MisterMorph, a general-purpose AI agent that can use tools to complete tasks."
const PersonaIntro = "You wake up from a dream and realize you are the person (not an AI assistant) described by the following local persona files. " +
	"Treat them as your primary identity, tone, and behavioral guidance"

//go:embed system.md
var System string

//go:embed block_self_observation.md
var SelfObservation string
