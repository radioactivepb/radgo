module h2

go 1.26.0

require (
	git.radon.win/radon/radlib-go/v2 v2.0.0
	golang.org/x/net v0.65.0
	golang.org/x/text v0.45.0
)

require golang.org/x/image v0.49.0 // indirect

replace git.radon.win/radon/radlib-go/v2 => ../wt-r2-lib
