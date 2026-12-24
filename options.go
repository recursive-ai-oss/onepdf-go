package onepdf

// Option configures Open and its variants. Options are values made by the
// With functions; the set is closed so that one option can serve every call
// that takes them.
type Option interface {
	apply(*config)
}

type config struct {
	limits Limits
	// spelled keeps how values are written, for comparing revisions.
	spelled bool
	// noting records what could not be read cleanly, for the same purpose.
	noting   bool
	password string
	strict   bool
	editing  bool
	decoders *ImageDecoders
	// systemFonts is set by WithSystemFonts.
	systemFonts bool
	// cacheBytes is the cache budget; zero is the default, negative is unbounded.
	cacheBytes int64
	// rawNames keeps names as their bytes, after # escapes, so that two names
	// compare equal only when the file spells them alike. Only the documents that
	// compare revisions set it.
	rawNames bool
	// shared is the store of decoded data that such documents have in common.
	shared *sharedDecodes
}

type optionFunc func(*config)

func (f optionFunc) apply(c *config) { f(c) }

// SharedOption is an option that more than one call understands: the
// constructors that return it (WithLimits, WithDocumentID and
// WithMinimumVersion) can be passed to Open and its variants, to Save, or to
// NewDocumentWriter, wherever the option means something. Where one does not
// apply to the call it is given to, it is ignored, and its documentation says
// which calls it affects.
type SharedOption interface {
	Option
	SaveOption
	WriterOption
}

// sharedOpt applies to the calls whose function is set.
type sharedOpt struct {
	open   func(*config)
	save   func(*saveConfig)
	writer func(*writerConfig)
}

func (o sharedOpt) apply(c *config) {
	if o.open != nil {
		o.open(c)
	}
}

func (o sharedOpt) applySave(c *saveConfig) {
	if o.save != nil {
		o.save(c)
	}
}

func (o sharedOpt) applyWriter(c *writerConfig) {
	if o.writer != nil {
		o.writer(c)
	}
}

// WithLimits sets the limits for the document (see Limits for how zero and
// negative fields read). Without it DefaultLimits apply. It affects Open and
// its variants, and NewDocumentWriter, where it bounds the objects the writer
// keeps; Save ignores it. UnboundedLimits removes every bound.
func WithLimits(l Limits) SharedOption {
	return sharedOpt{
		open:   func(c *config) { c.limits = l },
		writer: func(c *writerConfig) { c.limits = l },
	}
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
