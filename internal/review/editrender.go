package review

// EditRenderer returns a function that renders the new markdown of any block of doc, giving the
// HTML that RenderEditedBlock gives. It reads doc once, for drawing many edited blocks.
func EditRenderer(doc string, images map[string]ImageSource) func(markdown string) (string, error) {
	return newConverter(doc, images).render
}
