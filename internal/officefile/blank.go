// SPDX-License-Identifier: Apache-2.0

package officefile

import (
	"archive/zip"
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Blank makes the file a new item starts with: one empty page, sheet or slide. The parts are those
// that were opened, edited and saved in the real engine (docs/reports/of0-proof).
func Blank(f Format) ([]byte, error) {
	parts := blankParts[f]
	if parts == nil {
		return nil, fmt.Errorf("officefile: no blank file for the format %q", f)
	}
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	// The list of types comes first, as office programs write it, and sorts before every other part.
	for _, name := range slices.Sorted(maps.Keys(parts)) {
		w, err := archive.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(xmlHead + parts[name])); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

var blankParts = map[Format]map[string]string{Text: blankText, Spreadsheet: blankSpreadsheet, Presentation: blankPresentation}

const xmlHead = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"

const (
	drawingNames      = `xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"`
	relationNames     = `xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"`
	presentationNames = `xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"`
	slideNames        = drawingNames + ` ` + relationNames + ` ` + presentationNames
	sheetNames        = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`

	contentTypesPart = `[Content_Types].xml`
	rootRelations    = `_rels/.rels`
	officeType       = `application/vnd.openxmlformats-officedocument.`
)

// contentTypes lists the type of each part, given as pairs of a part and the end of its type.
func contentTypes(partsAndTypes ...string) string {
	var b strings.Builder
	b.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
		`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
		`<Default Extension="xml" ContentType="application/xml"/>`)
	for i := 0; i+1 < len(partsAndTypes); i += 2 {
		fmt.Fprintf(&b, `<Override PartName="/%s" ContentType="%s%s+xml"/>`, partsAndTypes[i], officeType, partsAndTypes[i+1])
	}
	b.WriteString(`</Types>`)
	return b.String()
}

// relations names what a part points to, given as pairs of a type and a target. The first is rId1.
func relations(typesAndTargets ...string) string {
	var b strings.Builder
	b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
	for i := 0; i+1 < len(typesAndTargets); i += 2 {
		fmt.Fprintf(&b, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/%s" Target="%s"/>`,
			i/2+1, typesAndTargets[i], typesAndTargets[i+1])
	}
	b.WriteString(`</Relationships>`)
	return b.String()
}

var blankText = map[string]string{
	contentTypesPart: contentTypes("word/document.xml", "wordprocessingml.document.main"),
	rootRelations:    relations("officeDocument", "word/document.xml"),
	"word/document.xml": `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/><w:sectPr>` +
		`<w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="708" w:footer="708" w:gutter="0"/>` +
		`</w:sectPr></w:body></w:document>`,
}

var blankSpreadsheet = map[string]string{
	contentTypesPart: contentTypes("xl/workbook.xml", "spreadsheetml.sheet.main", "xl/worksheets/sheet1.xml", "spreadsheetml.worksheet",
		"xl/styles.xml", "spreadsheetml.styles"),
	rootRelations:                relations("officeDocument", "xl/workbook.xml"),
	"xl/workbook.xml":            `<workbook ` + sheetNames + ` ` + relationNames + `><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
	"xl/_rels/workbook.xml.rels": relations("worksheet", "worksheets/sheet1.xml", "styles", "styles.xml"),
	"xl/styles.xml": `<styleSheet ` + sheetNames + `><fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts>` +
		`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
		`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
		`<cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs>` +
		`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`,
	"xl/worksheets/sheet1.xml": `<worksheet ` + sheetNames + `><sheetData/></worksheet>`,
}

const emptyGroup = `<p:nvGrpSpPr><p:cNvPr id="1" name=""/><p:cNvGrpSpPr/><p:nvPr/></p:nvGrpSpPr><p:grpSpPr/>`

// box is where a frame for text stands on a slide, in the unit of the format.
type box struct{ x, y, width, height int }

var (
	masterTitle = box{457200, 274638, 8229600, 1143000}
	slideTitle  = box{685800, 2130425, 7772400, 1470025}
	slideBelow  = box{1371600, 3886200, 6400800, 1752600}
)

func placeholder(id int, name, kind string, at box) string {
	n := strconv.Itoa
	return `<p:sp><p:nvSpPr><p:cNvPr id="` + n(id) + `" name="` + name + `"/><p:cNvSpPr><a:spLocks noGrp="1"/></p:cNvSpPr>` +
		`<p:nvPr><p:ph type="` + kind + `"/></p:nvPr></p:nvSpPr>` +
		`<p:spPr><a:xfrm><a:off x="` + n(at.x) + `" y="` + n(at.y) + `"/><a:ext cx="` + n(at.width) + `" cy="` + n(at.height) + `"/></a:xfrm></p:spPr>` +
		`<p:txBody><a:bodyPr/><a:lstStyle/><a:p><a:endParaRPr lang="en-US"/></a:p></p:txBody></p:sp>`
}

var titleAndBelow = `<p:spTree>` + emptyGroup + placeholder(2, "Title", "ctrTitle", slideTitle) + placeholder(3, "Subtitle", "subTitle", slideBelow) + `</p:spTree>`

var blankPresentation = map[string]string{
	contentTypesPart: contentTypes("ppt/presentation.xml", "presentationml.presentation.main",
		"ppt/slideMasters/slideMaster1.xml", "presentationml.slideMaster", "ppt/slideLayouts/slideLayout1.xml", "presentationml.slideLayout",
		"ppt/slides/slide1.xml", "presentationml.slide", "ppt/theme/theme1.xml", "theme", "ppt/presProps.xml", "presentationml.presProps",
		"ppt/viewProps.xml", "presentationml.viewProps", "ppt/tableStyles.xml", "presentationml.tableStyles"),
	rootRelations:         relations("officeDocument", "ppt/presentation.xml"),
	"ppt/presProps.xml":   `<p:presentationPr ` + slideNames + `/>`,
	"ppt/viewProps.xml":   `<p:viewPr ` + slideNames + `/>`,
	"ppt/tableStyles.xml": `<a:tblStyleLst ` + drawingNames + ` def="{5C22544A-7EE6-4342-B048-85BDC9FD1C3A}"/>`,
	"ppt/presentation.xml": `<p:presentation ` + slideNames + `><p:sldMasterIdLst><p:sldMasterId id="2147483648" r:id="rId1"/></p:sldMasterIdLst>` +
		`<p:sldIdLst><p:sldId id="256" r:id="rId2"/></p:sldIdLst><p:sldSz cx="9144000" cy="6858000" type="screen4x3"/><p:notesSz cx="6858000" cy="9144000"/></p:presentation>`,
	"ppt/_rels/presentation.xml.rels": relations("slideMaster", "slideMasters/slideMaster1.xml", "slide", "slides/slide1.xml", "theme", "theme/theme1.xml",
		"presProps", "presProps.xml", "viewProps", "viewProps.xml", "tableStyles", "tableStyles.xml"),
	"ppt/slideMasters/slideMaster1.xml": `<p:sldMaster ` + slideNames + `><p:cSld><p:spTree>` + emptyGroup + placeholder(2, "Title", "title", masterTitle) + `</p:spTree></p:cSld>` +
		`<p:clrMap bg1="lt1" tx1="dk1" bg2="lt2" tx2="dk2" accent1="accent1" accent2="accent2" accent3="accent3" accent4="accent4" accent5="accent5" accent6="accent6" hlink="hlink" folHlink="folHlink"/>` +
		`<p:sldLayoutIdLst><p:sldLayoutId id="2147483649" r:id="rId1"/></p:sldLayoutIdLst>` +
		`<p:txStyles><p:titleStyle><a:lvl1pPr><a:defRPr sz="4400"/></a:lvl1pPr></p:titleStyle><p:bodyStyle><a:lvl1pPr><a:defRPr sz="3200"/></a:lvl1pPr></p:bodyStyle>` +
		`<p:otherStyle><a:lvl1pPr><a:defRPr sz="1800"/></a:lvl1pPr></p:otherStyle></p:txStyles></p:sldMaster>`,
	"ppt/slideMasters/_rels/slideMaster1.xml.rels": relations("slideLayout", "../slideLayouts/slideLayout1.xml", "theme", "../theme/theme1.xml"),
	"ppt/slideLayouts/slideLayout1.xml":            `<p:sldLayout ` + slideNames + ` type="title"><p:cSld name="Title Slide">` + titleAndBelow + `</p:cSld></p:sldLayout>`,
	"ppt/slideLayouts/_rels/slideLayout1.xml.rels": relations("slideMaster", "../slideMasters/slideMaster1.xml"),
	"ppt/slides/slide1.xml":                        `<p:sld ` + slideNames + `><p:cSld>` + titleAndBelow + `</p:cSld></p:sld>`,
	"ppt/slides/_rels/slide1.xml.rels":             relations("slideLayout", "../slideLayouts/slideLayout1.xml"),
	"ppt/theme/theme1.xml":                         `<a:theme ` + drawingNames + ` name="Office"><a:themeElements>` + themeColors + themeFonts + themeStyles + `</a:themeElements></a:theme>`,
}

const (
	themeColors = `<a:clrScheme name="Office"><a:dk1><a:sysClr val="windowText" lastClr="000000"/></a:dk1><a:lt1><a:sysClr val="window" lastClr="FFFFFF"/></a:lt1>` +
		`<a:dk2><a:srgbClr val="44546A"/></a:dk2><a:lt2><a:srgbClr val="E7E6E6"/></a:lt2><a:accent1><a:srgbClr val="4472C4"/></a:accent1>` +
		`<a:accent2><a:srgbClr val="ED7D31"/></a:accent2><a:accent3><a:srgbClr val="A5A5A5"/></a:accent3><a:accent4><a:srgbClr val="FFC000"/></a:accent4>` +
		`<a:accent5><a:srgbClr val="5B9BD5"/></a:accent5><a:accent6><a:srgbClr val="70AD47"/></a:accent6><a:hlink><a:srgbClr val="0563C1"/></a:hlink>` +
		`<a:folHlink><a:srgbClr val="954F72"/></a:folHlink></a:clrScheme>`
	themeFonts = `<a:fontScheme name="Office"><a:majorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:majorFont>` +
		`<a:minorFont><a:latin typeface="Calibri"/><a:ea typeface=""/><a:cs typeface=""/></a:minorFont></a:fontScheme>`

	themeFill   = `<a:solidFill><a:schemeClr val="phClr"/></a:solidFill>`
	themeLine   = `<a:ln w="6350">` + themeFill + `</a:ln>`
	themeEffect = `<a:effectStyle><a:effectLst/></a:effectStyle>`
	// The format asks for three of each.
	themeStyles = `<a:fmtScheme name="Office"><a:fillStyleLst>` + themeFill + themeFill + themeFill + `</a:fillStyleLst>` +
		`<a:lnStyleLst>` + themeLine + themeLine + themeLine + `</a:lnStyleLst>` +
		`<a:effectStyleLst>` + themeEffect + themeEffect + themeEffect + `</a:effectStyleLst>` +
		`<a:bgFillStyleLst>` + themeFill + themeFill + themeFill + `</a:bgFillStyleLst></a:fmtScheme>`
)
