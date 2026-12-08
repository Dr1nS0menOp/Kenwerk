// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/csv"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// confluenceColumns are the columns of the tables of a space backup from Confluence in CSV
// form, in their order (spec 119). Every row a test writes is invented.
var confluenceColumns = map[string][]string{
	"spaces": {"spaceid", "spacename", "spacekey", "lowerspacekey", "spacedescid", "homepage", "creator", "creationdate",
		"lastmodifier", "lastmoddate", "spacetype", "spacestatus"},
	"content": {"contentid", "hibernateversion", "contenttype", "title", "lowertitle", "version", "creator", "creationdate",
		"lastmodifier", "lastmoddate", "versioncomment", "prevver", "content_status", "pageid", "spaceid", "child_position",
		"parentid", "messageid", "pluginkey", "pluginver", "parentccid", "draftpageid", "draftspacekey", "drafttype",
		"draftpageversion", "parentcommentid", "username", "navigationtype"},
	"bodycontent":                {"bodycontentid", "body", "contentid", "bodytypeid"},
	"label":                      {"labelid", "name", "owner", "namespace", "creationdate", "lastmoddate"},
	"content_label":              {"id", "labelid", "contentid", "pagetemplateid", "owner", "creationdate", "lastmoddate", "labelableid", "labelabletype"},
	"content_perm_set":           {"id", "cont_perm_type", "content_id", "creationdate", "lastmoddate"},
	"content_perm":               {"id", "cp_type", "username", "groupname", "external_group_id", "cps_id", "creator", "creationdate", "lastmodifier", "lastmoddate"},
	"content_restriction_states": {"content_id", "content_restriction_state", "creationdate", "lastmodificationdate", "creator", "creator_aaid", "lastmodifier", "lastmodifier_aaid", "row_id", "deleted_id"},
	"spacepermissions": {"permid", "spaceid", "permtype", "permgroupname", "externalgroupid", "permusername", "permalluserssubject",
		"creator", "creationdate", "lastmodifier", "lastmoddate", "active"},
	"user_mapping":      {"user_key", "username", "lower_username", "aaid"},
	"likes":             {"id", "contentid", "username", "creationdate", "sequencenum", "liked"},
	"contentproperties": {"propertyid", "propertyname", "stringval", "longval", "dateval", "contentid"},
	"links": {"linkid", "destpagetitle", "lowerdestpagetitle", "destspacekey", "lowerdestspacekey", "contentid", "creator",
		"creationdate", "lastmodifier", "lastmoddate"},
	"AO_BAF3AA_AOINLINE_TASK": {"assignee_user_key", "body", "complete_date", "complete_user_key", "content_id", "create_date",
		"creator_user_key", "due_date", "global_id", "id", "task_status", "update_date", "space_id", "content_visible", "space_visible",
		"page_title", "uuid"},
}

// The space every synthetic backup holds.
const (
	ConfluenceSpaceID  = 9001
	ConfluenceSpaceKey = "SYN"
	confluenceDate     = "2024-03-01 10:00:00.000"
)

// ConfluenceBackup builds a synthetic space backup from Confluence in CSV form. Tables are
// written as plain text under the name .csv.gz, as the format does, unless Gzipped names them.
type ConfluenceBackup struct {
	rows map[string][]map[string]string
	// Files are the files of the archive below attachments/, by their path below it.
	Files map[string][]byte
	// Gzipped are the tables written as real gzip.
	Gzipped map[string]bool
	// Extra are other entries, by their full name.
	Extra map[string][]byte
	// Prefix is a folder the whole backup sits in, as when a folder was zipped.
	Prefix string
	// NoDescriptor leaves the descriptor out.
	NoDescriptor bool
	next         int64
}

// NewConfluenceBackup starts a backup of one space, with no pages.
func NewConfluenceBackup() *ConfluenceBackup {
	b := &ConfluenceBackup{rows: map[string][]map[string]string{}, Files: map[string][]byte{}, Gzipped: map[string]bool{},
		Extra: map[string][]byte{}, next: 100}
	b.Add("spaces", map[string]string{"spaceid": strconv.Itoa(ConfluenceSpaceID), "spacename": "Synthetic space",
		"spacekey": ConfluenceSpaceKey, "lowerspacekey": "syn", "spacetype": "global", "spacestatus": "CURRENT"})
	return b
}

// Add writes a row of a table, by column name.
func (b *ConfluenceBackup) Add(table string, values map[string]string) {
	b.rows[table] = append(b.rows[table], values)
}

// SetHome makes a page the home page of the space.
func (b *ConfluenceBackup) SetHome(page int64) {
	b.rows["spaces"][0]["homepage"] = strconv.FormatInt(page, 10)
}

func (b *ConfluenceBackup) id() int64 {
	b.next++
	return b.next
}

func itoa(n int64) string {
	if n == 0 {
		return ""
	}
	return strconv.FormatInt(n, 10)
}

// Page adds a current page with its body in the storage format, and returns its id.
func (b *ConfluenceBackup) Page(title string, parent int64, position int, author, body string) int64 {
	id := b.id()
	b.Add("content", map[string]string{"contentid": itoa(id), "contenttype": "PAGE", "title": title, "version": "1",
		"creator": author, "creationdate": confluenceDate, "lastmodifier": author, "lastmoddate": confluenceDate,
		"content_status": "current", "spaceid": strconv.Itoa(ConfluenceSpaceID), "child_position": strconv.Itoa(position),
		"parentid": itoa(parent)})
	b.Body(id, body)
	return id
}

// Version adds an older version of a page, and returns its id.
func (b *ConfluenceBackup) Version(page int64, number int, title, author, when, body string) int64 {
	id := b.id()
	b.Add("content", map[string]string{"contentid": itoa(id), "contenttype": "PAGE", "title": title, "version": strconv.Itoa(number),
		"creator": author, "creationdate": when, "lastmodifier": author, "lastmoddate": when, "prevver": itoa(page),
		"content_status": "current", "spaceid": strconv.Itoa(ConfluenceSpaceID)})
	b.Body(id, body)
	return id
}

// SetVersion gives the current row of a page its version number.
func (b *ConfluenceBackup) SetVersion(page int64, number int) {
	for _, row := range b.rows["content"] {
		if row["contentid"] == itoa(page) {
			row["version"] = strconv.Itoa(number)
		}
	}
}

// Body adds the body of a row in the storage format.
func (b *ConfluenceBackup) Body(content int64, body string) {
	b.Add("bodycontent", map[string]string{"bodycontentid": itoa(b.id()), "body": body, "contentid": itoa(content), "bodytypeid": "2"})
}

// Comment adds a comment on a page, as a reply when replyTo is set, and returns its id.
func (b *ConfluenceBackup) Comment(page, replyTo int64, author, body string) int64 {
	id := b.id()
	b.Add("content", map[string]string{"contentid": itoa(id), "contenttype": "COMMENT", "version": "1", "creator": author,
		"creationdate": confluenceDate, "content_status": "current", "pageid": itoa(page), "parentcommentid": itoa(replyTo)})
	b.Body(id, body)
	return id
}

// File adds a file of a page, with its bytes in the archive unless data is nil, and returns its id.
func (b *ConfluenceBackup) File(page int64, name, author string, data []byte) int64 {
	id := b.id()
	b.Add("content", map[string]string{"contentid": itoa(id), "contenttype": "ATTACHMENT", "title": name, "version": "1",
		"creator": author, "creationdate": confluenceDate, "content_status": "current", "pageid": itoa(page)})
	if data != nil {
		b.Files[fmt.Sprintf("%d/%d/1", page, id)] = data
	}
	return id
}

// Label adds a global label to a page.
func (b *ConfluenceBackup) Label(content int64, name string) {
	label := b.id()
	b.Add("label", map[string]string{"labelid": itoa(label), "name": name, "namespace": "global"})
	b.Add("content_label", map[string]string{"id": itoa(b.id()), "labelid": itoa(label), "contentid": itoa(content)})
}

// Restrict adds a restriction of a page ("View" or "Edit") on a person's key or a group.
func (b *ConfluenceBackup) Restrict(content int64, kind, userKey, group string) {
	set := b.id()
	b.Add("content_perm_set", map[string]string{"id": itoa(set), "cont_perm_type": kind, "content_id": itoa(content)})
	b.Add("content_perm", map[string]string{"id": itoa(b.id()), "cp_type": kind, "username": userKey, "groupname": group, "cps_id": itoa(set)})
}

// Grant adds a permission of the space for a group, a person's key, or everyone.
func (b *ConfluenceBackup) Grant(permission, group, userKey string, everyone bool) {
	all := ""
	if everyone {
		all = "anonymous"
	}
	b.Add("spacepermissions", map[string]string{"permid": itoa(b.id()), "spaceid": strconv.Itoa(ConfluenceSpaceID), "permtype": permission,
		"permgroupname": group, "permusername": userKey, "permalluserssubject": all, "active": "t"})
}

// Person adds a person's key and account id, which is also the username.
func (b *ConfluenceBackup) Person(key, account string) {
	b.PersonNamed(key, account, account)
}

// PersonNamed adds a person's key with a username and an account id that differ. An account id
// may be empty, as in an export of a server that has no such ids.
func (b *ConfluenceBackup) PersonNamed(key, username, account string) {
	b.Add("user_mapping", map[string]string{"user_key": key, "username": username, "lower_username": strings.ToLower(username), "aaid": account})
}

// Property adds a content property of a page.
func (b *ConfluenceBackup) Property(content int64, name, value string) {
	b.Add("contentproperties", map[string]string{"propertyid": itoa(b.id()), "propertyname": name, "stringval": value, "contentid": itoa(content)})
}

// Link adds a link of a page to the page with a title, in a space when one is given.
func (b *ConfluenceBackup) Link(content int64, title, space string) {
	b.Add("links", map[string]string{"linkid": itoa(b.id()), "destpagetitle": title, "destspacekey": space, "contentid": itoa(content)})
}

// InlineTask adds a row of the task add-on: the number of a task on a page, and what the table says of it.
func (b *ConfluenceBackup) InlineTask(page, number int64, assignee, due, status string) {
	b.Add("AO_BAF3AA_AOINLINE_TASK", map[string]string{"content_id": itoa(page), "id": itoa(number), "assignee_user_key": assignee,
		"due_date": due, "task_status": status})
}

// Table renders one table as CSV text with its header.
func (b *ConfluenceBackup) Table(table string) ([]byte, error) {
	columns := confluenceColumns[table]
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	if err := w.Write(columns); err != nil {
		return nil, err
	}
	for _, row := range b.rows[table] {
		record := make([]string, len(columns))
		for i, column := range columns {
			record[i] = row[column]
		}
		if err := w.Write(record); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return out.Bytes(), w.Error()
}

// Zip writes the whole backup.
func (b *ConfluenceBackup) Zip() ([]byte, error) {
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	put := func(name string, data []byte) error {
		f, err := zw.Create(b.Prefix + name)
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		return err
	}
	if !b.NoDescriptor {
		if err := put("exportDescriptor.properties.gz", []byte("# synthetic\nexportType=space\n")); err != nil {
			return nil, err
		}
	}
	if err := b.putTables(put); err != nil {
		return nil, err
	}
	for _, files := range []map[string][]byte{prefixed("attachments/", b.Files), b.Extra} {
		for name, data := range files {
			if err := put(name, data); err != nil {
				return nil, err
			}
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// putTables writes every table, in the order of their names, gzipped where the test asks.
func (b *ConfluenceBackup) putTables(put func(name string, data []byte) error) error {
	tables := make([]string, 0, len(confluenceColumns))
	for table := range confluenceColumns {
		tables = append(tables, table)
	}
	sort.Strings(tables)
	for _, table := range tables {
		data, err := b.Table(table)
		if err != nil {
			return err
		}
		if b.Gzipped[table] {
			if data, err = gzipped(data); err != nil {
				return err
			}
		}
		if err := put(table+".csv.gz", data); err != nil {
			return err
		}
	}
	return nil
}

func gzipped(data []byte) ([]byte, error) {
	var z bytes.Buffer
	gw := gzip.NewWriter(&z)
	if _, err := gw.Write(data); err != nil {
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	return z.Bytes(), nil
}

func prefixed(prefix string, files map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(files))
	for name, data := range files {
		out[prefix+name] = data
	}
	return out
}
