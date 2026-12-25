module github.com/xuehan2007/gentle-pig/web-access-lean

go 1.26.0

require (
	github.com/Pi-in-Go/PiG/extensions/sdk v0.0.0
	github.com/MichaelKinsy/pigpen/websearch v0.0.0
)

require (
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace github.com/MichaelKinsy/pigpen/websearch => ../websearch-engine
