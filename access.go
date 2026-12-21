package hotline

import "fmt"

// Access is the number of an access privilege's bit in an AccessBitmap, from 0 to 63.
type Access uint8

// Access privileges, from the Hotline 1.9 protocol.
const (
	AccessDeleteFile       Access = 0  // File System Maintenance: Can Delete Files
	AccessUploadFile       Access = 1  // File System Maintenance: Can Upload Files
	AccessDownloadFile     Access = 2  // File System Maintenance: Can Download Files
	AccessRenameFile       Access = 3  // File System Maintenance: Can Rename Files
	AccessMoveFile         Access = 4  // File System Maintenance: Can Move Files
	AccessCreateFolder     Access = 5  // File System Maintenance: Can Create Folders
	AccessDeleteFolder     Access = 6  // File System Maintenance: Can Delete Folders
	AccessRenameFolder     Access = 7  // File System Maintenance: Can Rename Folders
	AccessMoveFolder       Access = 8  // File System Maintenance: Can Move Folders
	AccessReadChat         Access = 9  // Chat: Can Read Chat
	AccessSendChat         Access = 10 // Chat: Can Send Chat
	AccessOpenChat         Access = 11 // Chat: Can Initial Private Chat
	AccessCloseChat        Access = 12 // Present in the Hotline 1.9 protocol documentation, but seemingly unused
	AccessShowInList       Access = 13 // Present in the Hotline 1.9 protocol documentation, but seemingly unused
	AccessCreateUser       Access = 14 // User Maintenance: Can Create Accounts
	AccessDeleteUser       Access = 15 // User Maintenance: Can Delete Accounts
	AccessOpenUser         Access = 16 // User Maintenance: Can Read Accounts
	AccessModifyUser       Access = 17 // User Maintenance: Can Modify Accounts
	AccessChangeOwnPass    Access = 18 // Present in the Hotline 1.9 protocol documentation, but seemingly unused
	AccessNewsReadArt      Access = 20 // News: Can Read Articles
	AccessNewsPostArt      Access = 21 // News: Can Post Articles
	AccessDisconUser       Access = 22 // User Maintenance: Can Disconnect Users (Note: Turns username red in user list)
	AccessCannotBeDiscon   Access = 23 // User Maintenance: Cannot be Disconnected
	AccessGetClientInfo    Access = 24 // User Maintenance: Can Get User Info
	AccessUploadAnywhere   Access = 25 // File System Maintenance: Can Upload Anywhere
	AccessAnyName          Access = 26 // Miscellaneous: Can User Any Name
	AccessNoAgreement      Access = 27 // Miscellaneous: Don't Show Agreement
	AccessSetFileComment   Access = 28 // File System Maintenance: Can Comment Files
	AccessSetFolderComment Access = 29 // File System Maintenance: Can Comment Folders
	AccessViewDropBoxes    Access = 30 // File System Maintenance: Can View Drop Boxes
	AccessMakeAlias        Access = 31 // File System Maintenance: Can Make Aliases
	AccessBroadcast        Access = 32 // Messaging: Can Broadcast
	AccessNewsDeleteArt    Access = 33 // News: Can Delete Articles
	AccessNewsCreateCat    Access = 34 // News: Can Create Categories
	AccessNewsDeleteCat    Access = 35 // News: Can Delete Categories
	AccessNewsCreateFldr   Access = 36 // News: Can Create News Bundles
	AccessNewsDeleteFldr   Access = 37 // News: Can Delete News Bundles
	AccessUploadFolder     Access = 38 // File System Maintenance: Can Upload Folders
	AccessDownloadFolder   Access = 39 // File System Maintenance: Can Download Folders
	AccessSendPrivMsg      Access = 40 // Messaging: Can Send Messages (Note: 1.9 protocol doc incorrectly says this is bit 19)
)

// AccessBitmap holds an account's 64 access privileges, as sent in FieldUserAccess. Privilege 0 is
// the most significant bit of the first byte.
type AccessBitmap [8]byte

// Set grants privilege a. It panics if a is 64 or more.
func (bits *AccessBitmap) Set(a Access) {
	i, mask := a.position()
	bits[i] |= mask
}

// IsSet reports whether privilege a is granted. It panics if a is 64 or more.
func (bits *AccessBitmap) IsSet(a Access) bool {
	i, mask := a.position()
	return bits[i]&mask != 0
}

// position returns the byte of an AccessBitmap that holds a, and a's bit in that byte.
func (a Access) position() (int, byte) {
	if a >= 64 {
		panic(fmt.Sprintf("hotline: access privilege %d is out of range: an AccessBitmap holds 0 to 63", a))
	}
	return int(a / 8), 0x80 >> (a % 8)
}
