package text

import "recursiveai.org/go/onepdf/internal/textlayout"

// config holds the extraction settings the options write.
type config struct {
	Opts        textlayout.Options
	Parallelism int
	Retain      *bool
}

func defaultConfig() config { return config{Opts: textlayout.DefaultOptions()} }
