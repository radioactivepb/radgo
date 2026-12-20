package pdf

func ccittDecode(data []byte, parms Dict, max int64) ([]byte, error) {
	return nil, &UnsupportedFilterError{"CCITTFaxDecode"}
}
