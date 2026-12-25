package xlsx

import "sync"

// sharedParts holds what is read once for all the sheets, so that a program
// asking every sheet does not read a large part once for each.
type sharedParts struct {
	sheets []*Sheet // as Open found them

	// owners says which sheet the parts that belong to one sheet
	// (comments, threaded comments, drawings) are read for.
	ownersOnce sync.Once
	owners     map[string]*Sheet // by partKey

	// The pictures in cells, see richImages.
	richOnce sync.Once
	rich     []*richImage
	richErr  error

	// The persons part, see persons.
	personsOnce sync.Once
	persons     map[string]string
	personsErr  error
}

// owns reports whether a part that belongs to one sheet is read for this
// one: the first that has a relationship to it. A file pointing many sheets
// at one part would otherwise have it read, and its contents returned, once
// for each.
func (s *Sheet) owns(part string) bool {
	c := s.wb.shared
	c.ownersOnce.Do(func() {
		c.owners = map[string]*Sheet{}
		for _, sh := range c.sheets {
			// A sheet whose relationships can't be read claims
			// nothing; asking it for its parts gives the error.
			rels, _ := s.wb.pkg.Rels(sh.part)
			for _, r := range rels {
				if r.External || !r.HasType("/comments") && !r.HasType("/threadedComment") && !r.HasType("/drawing") {
					continue
				}
				if key := partKey(r.Target); c.owners[key] == nil {
					c.owners[key] = sh
				}
			}
		}
	})
	owner := c.owners[partKey(part)]
	return owner == nil || owner == s
}

// persons returns the names of the persons part by ID; don't change them.
func (wb *Workbook) persons() (map[string]string, error) {
	c := wb.shared
	c.personsOnce.Do(func() {
		if wb.personsPart != "" && wb.pkg.Has(wb.personsPart) {
			c.persons, c.personsErr = readPersons(wb.pkg, wb.personsPart)
		}
	})
	return c.persons, c.personsErr
}

// richImages is readRichImages, run once; don't change what it returns.
func (wb *Workbook) richImages() ([]*richImage, error) {
	c := wb.shared
	c.richOnce.Do(func() { c.rich, c.richErr = wb.readRichImages() })
	return c.rich, c.richErr
}
