// Package tag adds, reads, edits and removes the logical structure of a PDF
// document (ISO 32000-2 14.7 and 14.8): the structure tree, the marked content
// that ties it to the pages, and the artifact marks for what is not content.
//
// # Tagging an existing file
//
// There are two layers. The happy path, [Tag], takes a role for each block of a
// text extraction and builds the structure the rules in its documentation
// describe. The plan API ([NewPlan], [Element], [Apply]) gives full control over
// every element and every content reference; the happy path is built on it.
// [PlanBlocks] stops after the plan, so you can add to it before applying.
//
// The caller decides the roles. The package never guesses a role, never invents
// alternate text and never judges whether the roles are right. Pages look the
// same and extract the same afterwards: only marked-content operators are
// inserted, and text-showing operators are split at glyph boundaries without
// moving a glyph. A document that is already tagged is refused with an [Error]
// (reason AlreadyTagged); [Remove] makes it untagged first.
//
// Content is named with the constructors [Block], [Lines], [Words], [Cell],
// [Graphics] and [Annotation]. The text constructors take pages from
// [text.Extract] or [text.Page] with their glyphs kept, which is the default, and
// from the document being tagged.
//
// # Reading and editing the tree
//
// [Structure] reads the tree once and keeps it; [Tree], [Elem] and [Node] expose
// it, and their Set, MoveTo, Remove, WrapChildren and InsertChild methods change
// the dictionaries and keep /K, /P, /Pg and the parent tree in step. A tree is
// stale after [Refresh], [Remove], [Apply] or any other change to the document's
// structure; stale trees report [ErrStaleStructure], which also matches
// [onepdf.ErrNotEditable].
//
// Standard roles are the typed [Role]; a custom type name written in a file is
// a plain string in [Elem.Type] and [Tree.MapRole] maps it to a standard one.
//
// # Options
//
// Options are values from With... constructors and the option types are sealed. A
// constructor without arguments turns on something that is off by default; one that
// takes a bool controls something that is on by default.
package tag
