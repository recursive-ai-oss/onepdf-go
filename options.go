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
	editing  bool
	decoders *ImageDecoders
	// cacheBytes is the cache budget; zero is the default, negative is unbounded.
	cacheBytes int64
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

// WithEditing opens the document so that it can be changed and saved: the
// mutators of objects and of the document work, and every object the
// document reads stays in memory so that a change cannot be lost. Without it
// every mutator returns ErrNotEditable and the document only reads (Save and
// SaveIncremental still work and write what was read).
func WithEditing() Option {
	return optionFunc(func(c *config) { c.editing = true })
}

// WithObjectCacheBytes sets the approximate number of bytes the document's
// cache may hold: parsed objects, decoded object streams and decoded stream
// data. When the cache is full the least recently used entries go first, and
// a value larger than a quarter of the budget is not kept (decoded stream
// data) or larger than the budget (anything else). Zero keeps the default,
// 128 MiB; a negative value removes the bound. The figure counts what the
// library can measure, not the Go heap's overhead. A document opened with
// WithEditing also keeps every object it has read, outside the cache.
func WithObjectCacheBytes(n int64) Option {
	return optionFunc(func(c *config) { c.cacheBytes = n })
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
