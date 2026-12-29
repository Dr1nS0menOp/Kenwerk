// SPDX-License-Identifier: Apache-2.0

package confluenceapi

import "sort"

// Call is one kind of request the importer makes, with what a refusal of it has to say.
type Call struct {
	// Kind is the short, fixed word the report counts a hidden item by.
	Kind string
	// What names the content in a sentence: "the comments of a page".
	What string
	// Scopes are the scopes of a scoped token that the call needs (V6). They are read from the
	// security blocks of the vendor's published OpenAPI documents, 2026-12-20. For a call of the
	// older v1 interface the document names the granular scope as the second form beside a classic
	// one; a scoped token holds the granular form.
	Scopes []string
	// Item says that a refusal concerns one item and not the whole read: a page the token may not
	// see, and not a call the token may not make.
	Item bool
	// Space says that a missing answer means the space is gone.
	Space bool
	// First marks a call that checks a connection. Confluence Cloud answers a wrong or missing
	// credential with 404 (not found) and never with 401, so a 404 on these calls says that the token
	// was not accepted or has no access, and not that something is missing.
	First bool
}

// The calls of the read (CI2a). The calls of the later waves are listed in scopeList only, so that
// one token serves the whole import.
var (
	CallCurrentUser      = Call{Kind: "user", What: "the account of the token", Scopes: []string{"read:content-details:confluence"}, First: true}
	CallSpaces           = Call{Kind: "spaces", What: "the spaces of the site", Scopes: []string{"read:space:confluence"}, First: true}
	CallSpace            = Call{Kind: "space", What: "the space", Scopes: []string{"read:space:confluence"}, Space: true}
	CallPages            = Call{Kind: "pages", What: "the pages of the space", Scopes: []string{"read:page:confluence"}}
	CallPosts            = Call{Kind: "posts", What: "the posts of the space", Scopes: []string{"read:page:confluence"}}
	CallDescendants      = Call{Kind: "tree", What: "the tree of the space", Scopes: []string{"read:hierarchical-content:confluence"}, Item: true}
	CallFolder           = Call{Kind: "folders", What: "folders", Scopes: []string{"read:folder:confluence"}, Item: true}
	CallWhiteboard       = Call{Kind: "whiteboards", What: "whiteboards", Scopes: []string{"read:whiteboard:confluence"}, Item: true}
	CallDatabase         = Call{Kind: "databases", What: "databases", Scopes: []string{"read:database:confluence"}, Item: true}
	CallEmbed            = Call{Kind: "embeds", What: "smart links in the tree", Scopes: []string{"read:embed:confluence"}, Item: true}
	CallFooterComments   = Call{Kind: "comments", What: "the comments of a page", Scopes: []string{"read:comment:confluence"}, Item: true}
	CallInlineComments   = Call{Kind: "inline_comments", What: "the inline comments of a page", Scopes: []string{"read:comment:confluence"}, Item: true}
	CallAttachments      = Call{Kind: "files", What: "the files of a page", Scopes: []string{"read:attachment:confluence"}, Item: true}
	CallLabels           = Call{Kind: "labels", What: "the labels of a page", Scopes: []string{"read:page:confluence"}, Item: true}
	CallProperties       = Call{Kind: "properties", What: "the properties of a page", Scopes: []string{"read:page:confluence"}, Item: true}
	CallRestrictionState = Call{Kind: "restrictions", What: "the restrictions of a page", Scopes: []string{"read:page:confluence"}, Item: true}
	CallFolderState      = Call{Kind: "folder_restrictions", What: "the restrictions of a folder", Scopes: []string{"read:folder:confluence"}, Item: true}
	CallWhiteboardState  = Call{Kind: "whiteboard_restrictions", What: "the restrictions of a whiteboard", Scopes: []string{"read:whiteboard:confluence"}, Item: true}
	CallDatabaseState    = Call{Kind: "database_restrictions", What: "the restrictions of a database", Scopes: []string{"read:database:confluence"}, Item: true}
)

// The calls of the write (CI2b).
var (
	CallVersions     = Call{Kind: "versions", What: "the versions of a page", Scopes: []string{"read:page:confluence"}, Item: true}
	CallReplies      = Call{Kind: "replies", What: "the replies to a comment", Scopes: []string{"read:comment:confluence"}, Item: true}
	CallFileVersions = Call{Kind: "file_versions", What: "the versions of a file", Scopes: []string{"read:attachment:confluence"}, Item: true}
	CallDownload     = Call{Kind: "downloads", What: "the content of a file", Scopes: []string{"readonly:content.attachment:confluence"}, Item: true}
)

// scopeList is every scope that the import from a site needs, in all of its waves (CI2a to CI2f):
// the union of the security blocks of the calls it makes, with search and the download of files,
// which the vendor's documents do not show in the security blocks of the calls. All only read; the importer never holds a write scope.
var scopeList = []string{
	"readonly:content.attachment:confluence",
	"search:confluence",
	"read:attachment:confluence",
	"read:comment:confluence",
	"read:configuration:confluence",
	"read:content-details:confluence",
	"read:content.metadata:confluence",
	"read:database:confluence",
	"read:embed:confluence",
	"read:folder:confluence",
	"read:group:confluence",
	"read:hierarchical-content:confluence",
	"read:page:confluence",
	"read:space.permission:confluence",
	"read:space:confluence",
	"read:task:confluence",
	"read:template:confluence",
	"read:user:confluence",
	"read:whiteboard:confluence",
}

// optionalScopeList are scopes that make the import fuller and that it does without: custom content
// and the list of labels of the site.
var optionalScopeList = []string{
	"read:custom-content:confluence",
	"read:label:confluence",
}

// OptionalScopes lists the scopes a token may have besides those of Scopes, sorted.
func OptionalScopes() []string {
	out := append([]string(nil), optionalScopeList...)
	sort.Strings(out)
	return out
}

// Scopes lists the scopes a token needs for the whole import, sorted, for the screen and the guide.
func Scopes() []string {
	out := append([]string(nil), scopeList...)
	sort.Strings(out)
	return out
}
