module github.com/xuehan2007/gentle-pig/websearch-pig

go 1.26.0

require (
	github.com/MichaelKinsy/pigpen/websearch v0.0.0
	github.com/Pi-in-Go/PiG/extensions/sdk v0.0.0
)

require (
	github.com/ledongthuc/pdf v0.0.0-20261209143936-5d80f2d4399e // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

replace github.com/MichaelKinsy/pigpen/websearch => ../websearch-engine

