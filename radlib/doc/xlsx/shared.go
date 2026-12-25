package xlsx

import (
	"fmt"
	"math"
	"sync"
)

// sharedParts holds what is read once for all the sheets, so that a program
// asking every sheet does not read a large part once for each.
type sharedParts struct {
	sheets []*Sheet // as Open found them

	// owners is nil, or the only sheet that the parts belonging to one
	// sheet (comments, threaded comments, drawings) are read for; see
	// sharedPart.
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

	// The image parts read, by partKey, and what further ones may still
	// decompress to beyond their compressed sizes (see image).
	imageMu   sync.Mutex
	images    map[string]*sharedImage
	imageLeft int64
}

// sharedImage is an image part that has been read for a sheet. data is kept
// once a second sheet asks for it.
type sharedImage struct {
	first *Sheet
	data  []byte
}

// maxRepeatedParts bounds what reading parts again for each further sheet
// that refers to them may cost, as the bytes of XML parsed; reading a
// picture is about eight times as fast. A drawing with a logo on every
// sheet is far below it.
const maxRepeatedParts = 64 << 20

// sharedPart returns ErrTooLarge for a comments, threaded comments or
// drawing part that an earlier sheet refers to too, when the workbook
// shares so much this way that reading it for each sheet costs far more
// than the file's size. Each such part belongs to one sheet, but a file
// that shares a few is still read.
func (s *Sheet) sharedPart(part string) error {
	c := s.wb.shared
	c.ownersOnce.Do(func() { c.owners = s.wb.repeatedParts() })
	if owner := c.owners[partKey(part)]; owner != nil && owner != s && s.wb.maxPart != math.MaxInt64 {
		return fmt.Errorf("%w: sheets share comments or drawings past %d bytes", ErrTooLarge, maxRepeatedParts)
	}
	return nil
}

// repeatedParts returns the first sheet referring to each of the parts that
// belong to one sheet, by partKey, or nil when reading the parts for all
// the sheets stays within maxRepeatedParts.
func (wb *Workbook) repeatedParts() map[string]*Sheet {
	owners := map[string]*Sheet{}
	costs := map[string]int64{} // of the parts several sheets refer to
	var total int64
	for _, sh := range wb.shared.sheets {
		// A sheet whose relationships can't be read claims nothing;
		// asking it for its parts gives the error.
		rels, _ := wb.pkg.Rels(sh.part)
		for _, r := range rels {
			if r.External || !r.HasType("/comments") && !r.HasType("/threadedComment") && !r.HasType("/drawing") {
				continue
			}
			key := partKey(r.Target)
			switch owners[key] {
			case nil:
				owners[key] = sh
				continue
			case sh:
				continue // read once for a sheet
			}
			cost, ok := costs[key]
			if !ok {
				cost = wb.partCost(r.Target)
				costs[key] = cost
			}
			// Capped, so that adding up cannot overflow.
			total = min(total+cost, maxRepeatedParts+1)
		}
	}
	if total <= maxRepeatedParts {
		return nil
	}
	return owners
}

// partCost is what reading a part and the pictures it refers to costs, for
// maxRepeatedParts and at most a little more than it.
func (wb *Workbook) partCost(part string) int64 {
	size := func(part string) int64 { return min(wb.pkg.Size(part), 16*maxRepeatedParts) }
	cost := size(part)
	if !wb.noImages {
		seen := map[string]bool{}
		rels, _ := wb.pkg.Rels(part)
		for _, r := range rels {
			if key := partKey(r.Target); !r.External && !seen[key] {
				seen[key] = true
				cost += size(r.Target) / 8
			}
		}
	}
	return min(cost, maxRepeatedParts+1)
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
