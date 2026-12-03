package onepdf

// Option configures Open and its variants. Options are values made by the
// With functions; the set is closed so that one option can serve every call
// that takes them.
type Option interface {
	apply(*config)
}

type config struct {
	limits   Limits
	password string
	decoders *ImageDecoders
}

type optionFunc func(*config)

func (f optionFunc) apply(c *config) { f(c) }

// WithLimits sets the limits for the document (see Limits for how zero and
// negative fields read). Without it DefaultLimits apply.
func WithLimits(l Limits) Option {
	return optionFunc(func(c *config) { c.limits = l })
}

// WithPassword gives the password to try for an encrypted document. It may be
// the user or the owner password; without it the empty user password is tried.
func WithPassword(password string) Option {
	return optionFunc(func(c *config) { c.password = password })
}

func newConfig(opts []Option) config {
	var c config
	for _, o := range opts {
		if o != nil {
			o.apply(&c)
		}
	}
	c.limits = c.limits.withDefaults()
	return c
}
