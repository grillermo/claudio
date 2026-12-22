package review

import "strconv"

// BlockNumber turns "b12" into 12. Anything else is -1.
func BlockNumber(id string) int {
	if len(id) < 2 || id[0] != 'b' {
		return -1
	}
	n, err := strconv.ParseUint(id[1:], 10, 31) // no sign, no spaces
	if err != nil {
		return -1
	}
	return int(n)
}

// SectionRange is the range "Delete section" marks: the heading headingID through the last block
// before the next heading of the same or a higher level (or the end of the document).
func SectionRange(blocks []Block, headingID string) (startID, endID string, ok bool) {
	for i, b := range blocks {
		if b.ID != headingID {
			continue
		}
		if b.Kind != "heading" {
			return "", "", false
		}
		end := i
		for j := i + 1; j < len(blocks); j++ {
			if blocks[j].Kind == "heading" && blocks[j].Level <= b.Level {
				break
			}
			end = j
		}
		return b.ID, blocks[end].ID, true
	}
	return "", "", false
}
