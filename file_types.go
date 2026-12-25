package hotline

import (
	"path/filepath"
	"strings"
)

// FileType is a Mac file's type and creator codes.
type FileType struct {
	TypeCode    FourCC
	CreatorCode FourCC
}

// defaultFileType is the type of a file whose name has no known extension: a text file of
// SimpleText, whose creator code is ttxt in lower case. Classic Mac OS tells the two apart.
var defaultFileType = FileType{
	TypeCode:    "TEXT",
	CreatorCode: "ttxt",
}

var fileTypes = map[string]FileType{
	".sit": {
		TypeCode:    "SIT!",
		CreatorCode: "SIT!",
	},
	".pdf": {
		TypeCode:    "PDF ",
		CreatorCode: "CARO",
	},
	".gif": {
		TypeCode:    "GIFf",
		CreatorCode: "ogle",
	},
	".txt": {
		TypeCode:    "TEXT",
		CreatorCode: "ttxt",
	},
	".zip": {
		TypeCode:    "ZIP ",
		CreatorCode: "SITx",
	},
	".tgz": {
		TypeCode:    "Gzip",
		CreatorCode: "SITx",
	},
	".hqx": {
		TypeCode:    "TEXT",
		CreatorCode: "SITx",
	},
	".jpg": {
		TypeCode:    "JPEG",
		CreatorCode: "ogle",
	},
	".jpeg": {
		TypeCode:    "JPEG",
		CreatorCode: "ogle",
	},
	".img": {
		TypeCode:    "rohd",
		CreatorCode: "ddsk",
	},
	".sea": {
		TypeCode:    "APPL",
		CreatorCode: "aust",
	},
	".mov": {
		TypeCode:    "MooV",
		CreatorCode: "TVOD",
	},
	".incomplete": { // Partial file upload
		TypeCode:    "HTft",
		CreatorCode: "HTLC",
	},
}

// A small number of type codes are displayed in the GetInfo window with a friendly name instead of the 4 letter code
var friendlyCreatorNames = map[FourCC]string{
	"APPL": "Application Program",
	"HTbm": "Hotline Bookmark",
	"fldr": "Folder",
	"flda": "Folder Alias",
	"HTft": "Incomplete File",
	"SIT!": "StuffIt Archive",
	"TEXT": "Text File",
	"HTLC": "Hotline",
}

// FileTypeFromFilename returns the Mac file type for a file name's extension, or the type of a
// text file, TEXT/ttxt, for a name without a known extension.
func FileTypeFromFilename(filename string) FileType {
	fileExt := strings.ToLower(filepath.Ext(filename))
	ft, ok := fileTypes[fileExt]
	if ok {
		return ft
	}
	return defaultFileType
}
