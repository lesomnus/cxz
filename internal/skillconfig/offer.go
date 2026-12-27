package skillconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
)

// A Manager delivers skills by the digest of their contents. It offers a project
// the ones that its sessions may see; the project's runtime says which contents
// it does not have, and only those are sent, one skill at a time. So nothing is
// sent again at the start of a session, and no message or process ever holds
// more than one skill.

// Offered is a skill by its contents.
type Offered struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// Offer is what a project is to have: the skills, and which session gets which
// ([Plan], JSON).
type Offer struct {
	Skills []Offered
	Plan   []byte
}

// Part is a piece of a file of a skill. The files come in the order of their
// paths, and the pieces of one after another.
type Part struct {
	Path       string
	Executable bool
	// Size is how long the file is, all pieces together.
	Size int64
	Data []byte
}

// Deliverer is how the Manager reaches the project runtime.
type Deliverer interface {
	// OfferSkills answers the digests that are missing. When none is, the offer
	// is what the project has from then on.
	OfferSkills(context.Context, Offer) (missing []string, err error)
	SendSkill(ctx context.Context, digest string, files []File) error
}

// Receiver is the runtime itself.
type Receiver interface {
	OfferSkills(context.Context, Offer) (missing []string, err error)
	ReceiveSkill(ctx context.Context, digest string, next func() (Part, error)) error
}

// Parts cuts files into pieces to send, in the order that a [Receiver] takes.
func Parts(files []File, send func(Part) error) error {
	for _, f := range inOrder(files) {
		data := f.Data
		for {
			n := min(len(data), MaxPiece)
			if err := send(Part{Path: f.Path, Executable: f.Executable, Size: int64(len(f.Data)), Data: data[:n]}); err != nil {
				return err
			}
			if data = data[n:]; len(data) == 0 {
				break
			}
		}
	}
	return nil
}

// Next answers the parts one by one, for [Receive].
func Next(parts []Part) func() (Part, error) {
	return func() (Part, error) {
		if len(parts) == 0 {
			return Part{}, io.EOF
		}
		p := parts[0]
		parts = parts[1:]
		return p, nil
	}
}

// OfferFor lists the digests of every skill used in the project. A manager
// either offers all of them or reports why it cannot.
func OfferFor(root, project string) (offer Offer, err error) {
	c, err := Load(root)
	if err != nil {
		return offer, err
	}
	names := c.carried(project)
	if err := c.checkRoom(names); err != nil {
		return offer, err
	}
	for _, name := range names {
		offer.Skills = append(offer.Skills, Offered{Name: name, Digest: c.Skills[name].Digest})
	}
	offer.Plan, err = json.Marshal(c.Plan(project))
	return offer, err
}

// Offering reads the contents that were offered. They are [ErrChanged] when the
// skill has others by now, and then the offer is to be made anew.
func Offering(root string, v Offered) ([]File, error) {
	files, digest, err := Get(root, v.Name)
	if err != nil || digest == v.Digest {
		return files, err
	}
	// Somebody changed the files in the library themselves. They are what it has.
	if err = edit(root, func(c *Config) error {
		s := c.Skills[v.Name]
		s.contain(files)
		c.Skills[v.Name] = s
		return nil
	}); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%s was %w", v.Name, ErrChanged)
}

// Inline reports whether a skill is sent as its files within a call.
func Inline(files []File) bool {
	t := total{}
	for _, f := range files {
		t.files, t.bytes = t.files+1, t.bytes+int64(len(f.Data))
	}
	return t.within(InlineFiles, InlineBytes)
}
