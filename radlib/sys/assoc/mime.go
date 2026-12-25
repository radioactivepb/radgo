package assoc

import "encoding/xml"

type mimeInfo struct {
	XMLName xml.Name   `xml:"mime-info"`
	NS      string     `xml:"xmlns,attr"`
	Types   []mimeType `xml:"mime-type"`
}

type mimeType struct {
	Type    string     `xml:"type,attr"`
	Comment string     `xml:"comment,omitempty"`
	Icon    *mimeIcon  `xml:"icon,omitempty"`
	Globs   []mimeGlob `xml:"glob"`
}

type mimeIcon struct {
	Name string `xml:"name,attr"`
}

type mimeGlob struct {
	Pattern string `xml:"pattern,attr"`
}

// MIMEPackage returns a shared-mime-info package defining the file
// types, as RegisterContext installs it; packagers can ship it in
// /usr/share/mime/packages instead.
func MIMEPackage(types []FileType) []byte {
	info := mimeInfo{NS: "http://www.freedesktop.org/standards/shared-mime-info"}
	for _, f := range types {
		mt := mimeType{Type: f.MIME, Comment: f.Description}
		if f.Icon != "" {
			mt.Icon = &mimeIcon{Name: f.Icon}
		}
		for _, p := range f.Patterns {
			mt.Globs = append(mt.Globs, mimeGlob{Pattern: p})
		}
		info.Types = append(info.Types, mt)
	}
	b, _ := xml.MarshalIndent(info, "", "  ")
	return append([]byte(xml.Header), append(b, '\n')...)
}
