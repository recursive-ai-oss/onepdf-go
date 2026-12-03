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
	strict   bool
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

// WithStrict makes the document refuse damage instead of repairing it: every
// repair that would be a warning diagnostic is an error matching ErrFormat,
// from Open when the damage is in the structure, or from the read that meets
// it. Informational notes never fail. Limits are never repaired either way.
func WithStrict() Option {
	return optionFunc(func(c *config) { c.strict = true })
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
