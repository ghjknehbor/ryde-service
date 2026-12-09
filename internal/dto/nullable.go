package dto

// OptionalString turns a nullable string enum (*model.MatchMethod, *model.MatchResult) into a
// nullable JSON string.
func OptionalString[T ~string](v *T) *string {
	if v == nil {
		return nil
	}
	s := string(*v)
	return &s
}
