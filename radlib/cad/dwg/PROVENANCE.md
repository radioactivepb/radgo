# cad/dwg provenance

This package is a clean-room implementation. Its sources for the DWG
format are drawings saved by AutoCAD itself (see "Observed") and the Open Design Alliance's "Open Design Specification for .dwg
files", version 5.4.1 (cited below as "ODA spec" or by section, with
the printed page number, which equals the PDF page number). No
other DWG implementation, its documentation, or notes taken from one were
consulted. The specification PDF is not stored in this repository.

## Source of the specification

The project's owner gave the PDF to the writer on 2026-12-08 and confirmed
that on 2026-12-09.

Note: the spec citations below were checked against that PDF (by the
writer and by a fresh-context reviewer), but not against the copy
published on opendesign.com, which cannot be reached from the cloud
sessions. In that sense they are unverified against the published
spec.

Facts from other sources are cited with their source: Autodesk's public
DXF Reference (group-code meanings), drawings saved by AutoCAD itself
(see "Observed") and the Go standard library.

Each row names a structure, constant, checksum, bit code or section layout
used by the code, where the code uses it, and where it comes from.

## Bit-stream primitives

| Item | Code | Source |
|---|---|---|
| Bit order: bits fill bytes from the MSB down | bits.go `bit` | ODA spec §2.2 p. 7, §2.14.1 p. 15 (worked bit strings) |
| Raw values little-endian (RC, RS, RL, RD) | bits.go `rs`, `rl`, `rd` | §2 p. 6 ("all data ... little-endian") |
| B, BB codes | bits.go `bit`, `bb` | §2 p. 6 |
| BITSHORT codes 00 short / 01 byte / 10 = 0 / 11 = 256; negatives use the short form | bits.go `bs` | §2.2 p. 7; test vector `TestBitShortSpecExample` |
| BITLONG codes 00 long / 01 byte / 10 = 0 | bits.go `bl` | §2.3 p. 8; `TestBitLongSpecExample` |
| BITDOUBLE codes 00 RD / 01 = 1.0 / 10 = 0.0 | bits.go `bd` | §2.5 p. 8 |
| Modular char: 7 bits per byte, LSB group first, 0x80 continue, 0x40 in last byte = negative | bits.go `appendMC` | §2.6 pp. 9-11; examples 4610, 112823273, -1413 in `TestModularCharSpecExamples` |
| Modular short: 15 bits per LE short, 0x8000 continue | bits.go `appendMS` | §2.7 pp. 11-12; example 4650033 in `TestModularShortSpecExample` |
| Bit extrusion (R2000): 1 = (0,0,1), else 0 + 3BD | bits.go `beDefault` | §2.8 p. 12 |
| BitDouble with default: 00 default / 01 patch bytes 1-4 / 10 patch bytes 5-6 then 1-4 / 11 RD | bits.go `dd` | §2.9 p. 12 |
| Bit thickness (R2000): 1 = 0.0, else 0 + BD | bits.go `bt` | §2.10 p. 13 |
| CmColor R15: BS colour index | bits.go `cmc` | §2.11 p. 13 |
| Handle reference: CODE(4) COUNTER(4) then COUNTER bytes, MSB first; codes 2-5 | bits.go `handle` | §2.13 pp. 14-15; example 5.2.05.E7 in `TestHandleSpecExample` |
| T string: BS length then bytes, no terminator | bits.go `text` | §2 p. 6; length checked by decoding the R14 TEXT example "this is text", §20.4.3.1 p. 109 |

## Checksums

| Item | Code | Source |
|---|---|---|
| CRC table (256 x 16-bit), generated as reflected CRC-16 poly 0xA001 | crc.go `crcTable` | §2.14.1 pp. 15-16; all 256 generated entries were compared with the printed table once, spot entries in `TestCRCTableSpec` |
| CRC function (al = byte ^ low(dx); dx = (dx>>8) ^ table[al]) | crc.go `crc8` | §2.14.1 p. 16 |
| CRCs are byte aligned, stored as RS (little-endian) | crc.go, writer | §2.14.1 p. 15; R14 examples |
| File header CRC: seed 0, XOR 0x3CC4 for 5 locator records | crc.go `crcXor5` | §3.2.6 p. 20; checked on the R14 header dump §9 pp. 80-81 (`TestFileHeaderCRCSpecDump`) |
| Header variables CRC: seed 0xC0C1, covers the size field and data | crc.go `crcSeedSection` | §9 p. 80; checked on the R14 dump pp. 80-83 (covers from the size RL at 0x68) |
| Object CRC: seed 0xC0C1 over the MS size bytes and the data, stored LE | crc.go `crcSeedSection` | §20.1 p. 101 ("The CRC includes the size bytes"); the seed is not stated there, it was found by checking all 77 complete R14 object examples in §20.4 (all match; three in `TestObjectCRCSpecExamples`) |

## File structure (R2000)

| Item | Code | Source |
|---|---|---|
| Section order: file header, header variables, classes, padding, objects, object map, (free space), template, second header, image | file.go `assemble` | §3.1 p. 19 |
| Version ID "AC1015" for R2000; those of the later versions are the same way at the start of the file | file.go, dwg.go `R2000` to `R2018` | §3.2.1 p. 19 |
| Bytes 0x06-0x0C: six zeros and a one | file.go `assemble` | §3.2.1 p. 19 |
| Image seeker (RL) at 0x0D | file.go `assemble` | §3.2.2 p. 20 |
| Bytes 0x11-0x12 written as zero | file.go `assemble` | Not described in §3.2; zero in the R14 header dump, §9 p. 80 |
| DWGCODEPAGE (RS) at 0x13; value 30 | file.go `codePage` | §3.2.5 p. 20; the value is the one in the R14 dump (p. 80). The spec gives no table of code page numbers; only ASCII bytes are written |
| Locator count (RL) at 0x15, records of RC number, RL seeker, RL size; records 0 header, 1 classes, 2 object map, 3 unknown section, 4 template | file.go `assemble` | §3.2.6 p. 20 ("The Open Design Toolkit emits files with the first 5 sets only") |
| Header and classes locator sizes include the sentinels | file.go `sizedSection` | §3.2.6 p. 20 (record 0 "covers beginning and ending sentinels"); checked on the R14 dump: header size 0x1ED = 16+4+0x1C7+2+16 (p. 80) |
| File header sentinel 95 A0 4E 28 ... 4D 00 | file.go `sentFileHeader` | §3.2.6 p. 21 |
| Header section: start sentinel CF 7B 1F 23 ..., RL data size, data, RS CRC, end sentinel 30 84 E0 DC ... | file.go `sizedSection`, header.go | §9 pp. 70, 80 |
| Header data padded to a byte boundary | header.go | §9 p. 70 |
| Classes section: start sentinel 8D A1 C4 B8 ..., RL size, class records, RS CRC, end sentinel 72 5E 3B 47 ... | file.go `assemble` | §10.1 p. 84 |
| Class record (R13-R15): BS classnum, BS version, TV app name, TV C++ name, TV DXF name, B was-a-zombie, BS item class id 0x1F2 entity / 0x1F3 object | file.go `assemble` | §10.1 p. 84 |
| Class-based object types are 500 + index in the class list | file.go `classType` | §20.3 p. 106 |
| One long 0x0DCA after the classes, before the objects | file.go `assemble` | See Observed. §11 p. 86 has 0x200 bytes of padding here (§3.1 p. 19 says 200) |
| Objects follow in handle order | file.go `assemble` | §20 p. 100 ("The objects ... can appear in any order") |
| Object map: sections of a big-endian RS size, (handle offset MC, location offset MC) pairs from 0/0 in each section, big-endian CRC; last section empty (size 2); sections at most 2032, and up to 2049 in `Read` (`maxMapSection`), because AutoCAD writes some of 2033 (see "R2004 drawings") | file.go `assemble` | §23.1 p. 243; handle offsets are positive MCs (§2.6 p. 11); see Observed for the CRC seed and the start of each section |
| Unknown section (§25): not written, locator 3 is 0, 0 | file.go `assemble` | See Observed |
| Template data: RS description length 0, RS MEASUREMENT (0 English, 1 metric) | file.go `assemble` | §22 p. 242; §3.2.6 p. 20 (record 4) |
| Preview area: start sentinel 1F 25 6D 07 ..., RL overall size, RC images present (0), end sentinel E0 DA 92 F8 ... | file.go `assemble` | §14.2 pp. 90-91; see Observed for the size value |
| Object framing (R2000): MS size, BS type, RL size in bits, H handle (code 0), EED, then (objects) BL numreactors / (entities) the common entity data, object data, handle stream, padding, RS CRC | object.go | §20.1 pp. 100-101, §20.2 pp. 101-103 |
| RL = bit offset of the handle stream, counted from the start of the data after the MS size | object.go `finish` | §20.1 p. 100 ("number of bits before the handles"); the origin is checked on R14 examples (TEXT p. 109, VERTEX p. 115, ARC p. 118, LINE p. 120 and all table examples, where RL+16 equals the handle stream position) |
| Extended data: BS length, H application (code 5), raw items; BS 0 ends | object.go `writeEED` | §28 p. 261 |
| EED item 1000: code 0, RC length, RS code page (big-endian, see Observed), bytes (R13-R2004); item 1071: code 71, 4 bytes | object.go `eedString`, `eedLong` | §28 p. 261 |
| Fixed object type codes (TEXT 1, BLOCK 4, ENDBLK 5, SEQEND 6, VERTEX 2D 0x0A, POLYLINE 2D 0x0F, ARC 0x11, CIRCLE 0x12, LINE 0x13, ELLIPSE 0x23, SPLINE 0x24, DICTIONARY 0x2A, control objects and table entries 0x30-0x46, MLINESTYLE 0x49) | object.go | §20.3 pp. 104-105 |
| LAYOUT, PLACEHOLDER, DICTIONARYWDFLT are class-based, HATCH is 0x4E | file.go `classDefs` | §20.3 p. 105 (non-fixed list); §20.4.75 "HATCH (varies)", §20.4.84 "LAYOUT (varies)". The fixed table on the same page also lists HATCH 0x4E, ACDBPLACEHOLDER 0x50 and LAYOUT 0x52, so the spec contradicts itself; AutoCAD settles it (see Observed) |
| Polylines of R2000 written as 2D POLYLINE + VERTEX + SEQEND, not LWPOLYLINE | entities.go `polyline` | LWPLINE (§20.4.85 pp. 204-205) has no closed bit in its list of flags. 2D POLYLINE has a fixed type and the DXF closed flag (§20.4.16). R2004 has LWPOLYLINE, with the flags of AutoCAD (see "R2004 drawings") |

## Header variables

| Item | Code | Source |
|---|---|---|
| R2000 header variable list and order (R13-R14 only, R2004+ and later items left out; Pre-2004 and R13-R18 items kept) | header.go `writeHeaderVars`; reader_test.go `readHeaderVars` | §9 pp. 70-80 |
| Unknown leading values 412148564080.0, 1.0 x3, four empty strings, BL 24, BL 0 | header.go | §9 p. 70 (defaults given there) |
| DIMPOST and DIMAPOST (TV) follow the R2000 UCS items | header.go | §9 p. 75 (they are under "R2000+ Only"); confirmed by decoding the R14 dump, which only parses without them |
| HANDSEED as a code-0 handle in the data stream | header.go | §9 p. 73 |
| Default values (switches, PROXYGRAPHICS 1, TREEDEPTH 3020, LUNITS 2, LUPREC 4, SPLINESEGS 8, SURFU/V and SURFTAB 6, SHADEDGE 3, SHADEDIF 70, MAXACTVP 48, ISOLINES 4, TEXTQLTY 50, TEXTSIZE 0.2, TRACEWID 0.05, SKETCHINC 0.1, FILLETRAD 0.5, CHAMFERA/B 0.5, CHAMFERC 1, FACETRES 0.5, paper space limits 12 x 9, extents 1e20/-1e20, MENUNAME ".") | header.go | The R14 header dump of an empty drawing, §9 pp. 80-83, decoded with the §9 layout (the decode ends exactly at the data end) |
| Dimension variable defaults (DIMASZ 0.18, DIMEXO 0.0625, DIMDLI 0.38, DIMEXE 0.18, DIMTXT 0.18, DIMCEN 0.09, DIMALTF 25.4, DIMGAP 0.09, DIMTIH/DIMTOH on, DIMALTD 2, DIMTOLJ 1, DIMFIT 3, DIMUNIT 2, DIMDEC/DIMTDEC 4, DIMALTU/DIMALTTD 2) | header.go, tables.go `writeDimstyle` | The same R14 dump, and the STANDARD DIMSTYLE example §20.4.68.1 p. 182 (same values) |
| R2000-only dimension values: DIMLUNIT = R14 DIMUNIT (2), DIMATFIT = R14 DIMFIT (3), DIMADEC, DIMFRAC, DIMTMOVE, DIMAZIN, DIMALTRND 0, DIMDSEP '.' (46) | header.go, tables.go | No spec value; chosen as the R14 equivalents. Not load-bearing for the file structure (they only affect new dimensions) |
| DIMLWD, DIMLWE = -2 (ByBlock) | header.go, tables.go | Autodesk's public LineWeight enum (ByBlock = -2, ByLayer = -1), https://help.autodesk.com/cloudhelp/2024/ENU/OARX-ManagedRefGuide/files/OARX-ManagedRefGuide-Autodesk_AutoCAD_DatabaseServices_LineWeight.html. The public DXF Reference HEADER page contradicts it for $DIMLWD/$DIMLWE (it lists -2 = ByLayer, -1 = ByBlock); the enum is followed, and it agrees with cad/drawing's LineweightByBlock. The BS field is from §9 p. 78 and §20.4.68 p. 181 |
| TSTACKALIGN 1, TSTACKSIZE 70 | header.go | §9 p. 78 (defaults given there) |
| Flags BL: CELWEIGHT & 0x1F, LWDISPLAY = !(0x200), XEDIT = !(0x400), EXTNAMES 0x800, PSTYLEMODE 0x2000 | header.go | §9 p. 79; values (LWDISPLAY on, EXTNAMES 1, PSTYLEMODE 1 colour dependent) as cad/dxf writes them, meanings from the Autodesk DXF Reference |
| INSUNITS 4 mm / 1 in / 0 unitless; MEASUREMENT 1 for mm | file.go `assemble` | Autodesk DXF Reference ($INSUNITS, $MEASUREMENT), as cad/dxf |
| TDCREATE etc. as Julian day and milliseconds | header.go | §9 p. 73; the day number form checked on the R14 dump (2450869 = 1998-02-24, the dump's date) |
| Four trailing unknown BS (written 0) | header.go | §9 p. 80 ("R14+ ... do not seem to be required") |
| FINGERPRINTGUID and VERSIONGUID as TV | header.go | §9 p. 79; the brace form is the usual registry GUID text form; values are derived from a SHA-256 of the objects (Go crypto/sha256) so output is deterministic |

## Tables and objects

| Item | Code | Source |
|---|---|---|
| Common table entry fields: TV name, B 64-flag, BS xrefindex+1, B xdep | tables.go `tableEntry` | §20.4.54 p. 161 (and every table entry prescription); the 64-flag is set as in all R14 table examples (decoded) |
| Non-entity common handles: parent (soft pointer), reactors, xdictionary (hard owner) | object.go `ownerAndXdict`, `dictHandles` | §20.1 p. 101 |
| Control objects: BL count; handles NULL owner, xdictionary, entries (soft owner) | tables.go `control` | §20.4.51, .53, .55, .57, .59, .61, .63, .65, .67, .69 (pp. 157-183); decoded R14 examples |
| BLOCK CONTROL: count excludes *MODEL_SPACE and *PAPER_SPACE, which follow as hard owners, model space first | file.go `build` | §20.4.51 p. 158; R14 example (p. 158) |
| LTYPE CONTROL: BYBLOCK then BYLAYER as hard owners after the counted entries | file.go `build` | §20.4.57 p. 165 names both; the order is that of the R14 example, whose handles match the header's BYBLOCK and BYLAYER |
| LAYER: entry fields, BS values (frozen 1, off 2, frozen new 4, locked 8, plot 16, lineweight 0x03E0), CMC colour; handles control, xdic, xref block, plot style, linetype | tables.go `writeLayer` | §20.4.54 pp. 161-162. The spec calls bit 2 "on"; AutoCAD sets it for a layer that is off. The trailing "Unknown handle" is left out, as AutoCAD does (see Observed) |
| Layer settings: frozen, off, locked, plot and lineweight, each from its field of `drawing.Layer`; frozen in new viewports is never set | tables.go `layerFlags` | The LAYER row above for the bits, "Layer flags" and "Lineweight codes" in Observed for their values. The layer weights in the tests are only the default one of AutoCAD's own files |
| Colour of a layer that is off | tables.go `writeLayer` | Written as for one that is on: the off bit is the state. AutoCAD 2004 stores a positive index for such a layer in a drawing of its own format, opens a file written this way, hides the layer and finds no errors in AUDIT |
| Layer linetype: the hard pointer to the LTYPE, Continuous if the drawing does not list the name | tables.go `writeLayer`, file.go `build` | §20.4.54 p. 162 |
| Layer plot style points to the placeholder | tables.go | §20.4.54 p. 162 ("by default points to PLACEHOLDER") |
| SHAPEFILE (text style): vertical, shape file bits, BD fixed height, width, oblique, RC generation, BD last height, TV font, TV big font; handles control, xdic, xref | tables.go `writeStyle` | §20.4.56 pp. 163-164; decoded R14 example |
| TrueType descriptor in the style's EED: string, then a 1071 long with bold 0x02000000, italic 0x01000000 | tables.go `writeStyle` | §20.4.56 p. 163 gives the 1071 flags. The string item differs: p. 163 lists "1001 Font file name", while the code writes a 1000 item holding the family name, as cad/dxf does from the Autodesk DXF Reference (STYLE XDATA); flags value 34 also from cad/dxf. AutoCAD writes the same (see Observed) |
| Font file of a bold or italic style: the face's own, such as arialbd.ttf | tables.go `writeStyle`, internal/fontfile | Observed for bold Arial in an R2004 drawing (see "R2004 drawings"); the other names are those of Microsoft's Windows 11 font list. Not seen in a file of 2007 or later |
| LTYPE: TV description, BD pattern length, RC 'A', RC dash count, per dash BD length, BS shape code, RD x/y offset, BD scale, BD rotation, BS shape flag; 256-byte strings area; handles control, xdic, xref, one shape file per dash | tables.go `writeLtype` | §20.4.58 pp. 165-166 |
| VPORT: fields and order; aspect stored as ratio x view height; view mode bits 0,1,2 then NOT bit 4; UCSICON 2 bits; R2000 UCS fields; handles control, xdic, xref, named UCS, base UCS | tables.go `writeVport` | §20.4.64 pp. 172-175; decoded R14 example (view mode reads 0001) |
| VPORT values (circle zoom 1000, fast zoom, UCSICON 3, grid and snap 10) | tables.go | As cad/dxf writes the *Active VPORT |
| APPID: entry, RC unknown 0; handles control, xdic, xref | tables.go `writeAppid` | §20.4.66 pp. 176-177; decoded R14 example |
| DIMSTYLE (R2000 field list and handles 340-344) | tables.go `writeDimstyle` | §20.4.68 pp. 178-182 |
| BLOCK HEADER: entry, flags, base point, xref path, insert count (single 0), description, preview size; handles control, xdic, NULL, BLOCK, first/last entity, ENDBLK, layout | tables.go `writeBlockRecord` | §20.4.52 pp. 158-160 |
| BLOCK (TV name) and ENDBLK entities | tables.go | §20.4.6-7 p. 111 |
| DICTIONARY: BL count, BS cloning flag, RC hard owner flag, names; handles parent, xdic, items (soft owner) | tables.go `writeDict` | §20.4.44 pp. 147-148; decoded R14 example |
| DICTIONARYWDFLT adds the default entry (hard pointer) | tables.go `writeDict` | §20.4.45 p. 148 |
| MLINESTYLE: name, description, BS flags, CMC fill, BD angles (radians), RC count, per element BD offset, CMC colour, BS linetype index | tables.go `writeMlinestyle` | §20.4.73 pp. 185-186; radians from the decoded R14 example (π/2) |
| LAYOUT: plot settings fields (R2000: plot view name as T), layout fields; handles parent, xdic, block record, last viewport, base UCS, named UCS | tables.go `writeLayout` | §20.4.84 pp. 202-204 |
| VIEWPORT (R2000): centre 3BD, width, height BD, target 3BD, direction 3BD, twist, view height, lens, front clip, back clip, snap angle BD, view centre, snap base, snap spacing, grid spacing 2RD, circle zoom BS, frozen layer count BL, status flags BL, style sheet TV, render mode RC, UCS at origin B, UCS per viewport B, UCS origin and axes 3BD, elevation BD, orthographic type BS; handles frozen layers, clip boundary, VP ENT HDR, named UCS, base UCS | layout.go `writeViewport`, `viewport` | §20.4.38 pp. 133-135, checked against the PDF after the code was written from AutoCAD's file: same fields, same order. The spec calls the clip boundary a soft pointer; the null handle here has the code of a hard pointer. All 24 viewports in it decode to the values of the DXF it was made from and to the exact end their RL gives (see Observed) |
| VP ENT HDR: entry, B on; handles control, xdic, xref block, viewport (soft pointer), next header | layout.go `writeVpent` | §20.4.70 pp. 183-184, its control object §20.4.69 pp. 182-183; checked against the PDF after the code was written from AutoCAD's file. The spec has the same fields, but calls the viewport a soft owner and the last handle the "previous vport ent header"; AutoCAD writes a soft pointer and the next header (see Observed) |
| Viewport values: status flags 32992 and 49376 (32 UCS icon shown, 64 icon at origin, 128 fast zoom, 16384 scale locked, 32768 always on), circle zoom 1000, lens 50, snap and grid 10 | cad/internal/sheet, layout.go | Autodesk DXF Reference (VIEWPORT group 90), as cad/dxf writes them; AutoCAD keeps them |
| Paper names such as ANSI_B_(17.00_x_11.00_Inches), plotter none_device | cad/internal/sheet | Names AutoCAD's own page setup shows; AutoCAD 2004 keeps those cad/dxf writes |
| Root dictionary entries ACAD_GROUP, ACAD_LAYOUT, ACAD_MLINESTYLE, ACAD_PLOTSTYLENAME and their contents; layout and plot setting values | file.go `build`, tables.go | As cad/dxf writes them (Autodesk DXF Reference names); ACAD_PLOTSETTINGS (empty) added for the header's PLOTSETTINGS handle (§9 p. 78) |
| Object names *Model_Space, *Paper_Space, ByBlock, ByLayer, Continuous, Standard, *Active, ACAD | file.go, tables.go | Autodesk DXF Reference, as cad/dxf |

## Entities

| Item | Code | Source |
|---|---|---|
| Common entity data (R2000): B graphic flag, BB entity mode, BL reactors, B nolinks, CMC colour, BD linetype scale, BB linetype flags, BB plot style flags, BS invisibility, RC lineweight | object.go `newEntity` | §20.4.1 pp. 106-107, §20.2 pp. 101-103 |
| Entity modes 0 owned, 1 paper space, 2 model space | object.go | §20.2 p. 103 |
| Common entity handles: [owner], [reactors], xdictionary, [previous, next if nolinks 0], layer, [linetype if flags 11] | object.go `newEntity` | §20.4.2 pp. 107-108 |
| Previous/next links: first entity's previous and last entity's next are null; vertices link to each other; SEQEND has none | entities.go, file.go | Decoded R14 examples: TEXT p. 109, VERTEX p. 115 and 3D VERTEX p. 115, POLYLINE p. 117, SEQEND p. 112 |
| BLOCK/ENDBLK of model and paper space without owner (mode 2 / 1) | tables.go `writeBlockRecord` | The R14 ENDBLK example (p. 111) has mode 2 and no owner; mode 1 for paper space follows the mode definitions of §20.2 p. 103 |
| Colour ACI semantics (0 ByBlock, 256 ByLayer) | entities.go `aci` | Autodesk DXF Reference group 62, as cad/dxf |
| LINE (R2000): B Z's zero, RD x1, DD x2, RD y1, DD y2, BT, BE | entities.go | §20.4.21 p. 120 |
| CIRCLE: 3BD centre, BD radius, BT, BE | entities.go | §20.4.20 pp. 119-120 |
| ARC: as CIRCLE then BD start and end angle, in radians | entities.go | §20.4.18 p. 118; radians from the decoded R14 example (2.11, 3.91) |
| ELLIPSE: 3BD centre, 3BD major axis, 3BD extrusion, BD ratio, BD start/end parameter (radians) | entities.go | §20.4.39 p. 136 |
| SPLINE scenario 1: BL scenario, BL degree, B rational, B closed, B periodic, BD knot and control tolerances, BL knots, BL points, B weights, knots BD, points 3BD | entities.go | §20.4.40 pp. 136-138; both R14 examples decoded |
| TEXT (R2000): RC data flags, RD elevation, 2RD insertion, 2DD alignment, BE, BT, RD oblique, RD rotation, RD height, RD width, TV value, BS generation, BS horizontal and vertical alignment; style handle | entities.go `text` | §20.4.3 pp. 108-109 |
| TEXT generation: 2 backwards, 4 upside down | entities.go `text`, read.go `text` | Autodesk's DXF Reference, TEXT group 71, whose value the DWG field holds. The start of an aligned text that is mirrored is the mirror image of the plain one's (textstart.go): worked out, as no sample has such a text |
| Text angles in radians | entities.go `rad` | Not stated for TEXT; SHAPE (§20.4.37 p. 132) states radians for the same groups 50/51, and ARC angles decode as radians |
| 2D POLYLINE: BS flags, BS curve type, BD start/end width, BT, BD elevation, BE; handles first/last vertex (soft pointer), SEQEND (hard owner) | entities.go `polyline` | §20.4.16 pp. 116-117 |
| VERTEX 2D: RC flags, 3BD point, BD start width (negative = both widths, no end width), [BD end width], BD bulge, BD tangent | entities.go `polyline` | §20.4.11 p. 114; flags as a raw char ("NOT bit-pair-coded") confirmed by the decoded R14 example |
| SEQEND | entities.go | §20.4.8 p. 112 |
| Polyline flags 1 closed, 128 continuous linetype; width semantics | entities.go | Autodesk DXF Reference (POLYLINE group 70), as cad/dxf sets for LWPOLYLINE |
| HATCH (R2000): BD z, 3BD extrusion, TV name, B solid, B associative, BL paths, polyline paths (BL flag, B bulges, B closed, BL count, 2RD points, [BD bulge], BL boundary handles), BS style, BS pattern type, BL seed points | entities.go `hatch` | §20.4.75 pp. 188-191 |
| Hatch values: name SOLID, path flags 2 (+1 external for the first), style 0 odd parity, pattern type 1 | entities.go | Autodesk DXF Reference (HATCH groups 2, 92, 75, 76), as cad/dxf |

## Reader (Read, read.go, bitread.go)

`Read` is the test-only reader of the writer's first version, made
public and hardened. It was written from the same spec by the same
author as the writer, independently of the writer's code, and uses only
the structures cited in the tables above; each decoder carries the
section and page of the structure it reads. Nothing else was consulted:
no other DWG reader, its code or its documentation.

| Item | Code | Source |
|---|---|---|
| Bit codes B, BB, RC, RS, RL, RD, BS, BL, BD, DD, BT, BE, H, T, MC, MS | bitread.go | §2.2-§2.13 pp. 7-15, as in "Bit-stream primitives" above; the reader tests decode the spec's worked examples (bits_test.go) |
| A handle counter over 8 bytes is an error | bitread.go `handle` | A handle is at most 8 bytes in a 64-bit value; not stated in §2.13, which gives the 4-bit counter only |
| Version ID: AC1015, AC1018, AC1021, AC1024, AC1027 and AC1032 read; other AC1xxx versions unsupported | read.go `checkVersion` | §3.2.1 p. 19 |
| Section locators: 3 to 6 records accepted, records 0-2 required; header CRC checked for 5 records (XOR 0x3CC4) | read.go `parseFile` | §3.2.6 p. 20. The XOR values for other record counts are not used, so the CRC is not checked for them |
| Header and object CRCs checked; object map and classes CRCs not checked | read.go | Header §9 p. 80 and objects §20.1 p. 101 have spec-checked seeds (see "Checksums"); the object map and classes seeds are known only from AutoCAD's files (see Observed), and `Read` does not depend on them. The strict test reader checks them |
| Header variables read for INSUNITS, EXTMIN, EXTMAX and the table, dictionary and block record handles | read.go `readHeaderVars` | §9 pp. 70-80 (same order as header.go) |
| Classes: item class ID 0x1F2 marks an entity class | read.go `parseFile`, `isEntity` | §10.1 p. 84 |
| Fixed entity type codes (types 1-0x29 except 0, and 0x2C-0x2F, 0x4D, 0x4E) | read.go `isEntity` | §20.3 pp. 104-105 |
| Object framing, EED, common entity and object data, reactor and xdictionary handles | read.go `readObject`, `common` | §20.1 pp. 100-101, §20.2 pp. 101-103, §20.4.1-2 pp. 106-108, §28 p. 261 |
| Entities with a graphic image, a plot style handle (flags 11), "nolinks" set (the neighbours have the handles one less and one more) and the relative handle codes 6, 8, A and C | read.go `readObject`, `ref` | §20.4.1 pp. 105-107, §2.13 pp. 14-15. `Write` makes none of them; tests in forms_test.go |
| Tables, block record, entity prescriptions | read.go | The same sections as the writer: LAYER §20.4.54, SHAPEFILE §20.4.56, LTYPE §20.4.58, control objects §20.4.51-67, BLOCK HEADER §20.4.52, LINE §20.4.21, CIRCLE §20.4.20, ARC §20.4.18, ELLIPSE §20.4.39, SPLINE §20.4.40, TEXT §20.4.3, 2D POLYLINE §20.4.16, VERTEX 2D §20.4.11, SEQEND §20.4.8, HATCH §20.4.75 |
| LWPOLYLINE, in R2000 and R2004: BS flags; by them BD constant width, BD elevation, BD thickness, 3BD normal; BL points, BL bulges, BL pairs of widths; the first point 2RD, the others 2DD from the one before; bulges BD, widths 2BD. `Write` makes it for R2004 | read.go and entities.go `lwpolyline` | §20.4.85 pp. 204-205; its example (pp. 205-206) decodes in `TestLwpolylineSpecExample`. Type 0x4D from the fixed table (§20.3 p. 105), or a class named LWPOLYLINE (the same page lists it as LWPLINE among the types that vary). Closed is 512 and the linetype running on through the vertices 256, from the AutoCAD files (see "R2004 drawings"); the example has 512 too. The data must end where the RL says, so an unknown flag that adds a field is an error; one that adds none is ignored |
| Lineweight codes | read.go `style`, `readLayer` | lineweight.go (see Observed). On a layer any code but 0 to 23 reads as the default |
| Layer states | read.go `readLayer` | tables.go `layerFlags`. A negative colour also reads as off, as DXF group 62 has it (Autodesk DXF Reference, LAYER); no such DWG file was seen |
| Strings: the code page of the file header for bytes over 0x7F, \U+XXXX escapes (4 hex digits, surrogate pairs joined), TEXT %% control codes | read.go `decodeString`, `controlCodes` | As cad/dxf's Read (Autodesk DXF Reference conventions); radlib text/textenc for the code pages. The spec has no table of their numbers (§3.2.5 p. 20). In 402 drawings with a DXF file beside them, 28 goes with ANSI_1250 (2), 29 with ANSI_1251 (36) and 30 with ANSI_1252 (364); one more file with 30 says ANSI_936. All other numbers read as Windows-1252, since what they stand for was not seen often enough. None of the drawings has such bytes under 28 or 29 |
| Result in the form cad/dxf's Read gives (layer "0" as "", palette colour for ACI 1-255, Standard left out, units 1 inches / 0 unitless / else mm, zero TEXT height from the style; the start and width of aligned TEXT are those Write worked out) | read.go `toDrawing`, `style` | cad/dxf reader.go, so DWG and DXF of one drawing compare equal |
| Limits: file size, object map entries, entities, vertices, decode work 4 x size + 1 MiB, where the size is the file's or, for R2004, what the pages of its objects hold (not their pages of zeros) | read.go | This package's choice (radlib hostile-input rule) |

## R2004 (AC1018)

Written from the spec, then corrected with four drawings saved by AutoCAD
2004 in this format (see "R2004 drawings" under "Observed"). AutoCAD
2004 opens the files that `Write` makes. What is not here is as in R2000.

### Container

| Item | Code | Source |
|---|---|---|
| Fields of the file header; the last 0x14 bytes from the number sequence | container.go `writeContainer`, `openContainer` | §4.1 pp. 22-24 |
| Application version 25 at 0x11 | file2004.go `appVersion` | §4.1 p. 22 for the field; the value is what AutoCAD 2004 writes at the same place of an R2000 file (see Observed) |
| Magic number sequence, seed 1, x 0x343FD + 0x269EC3, bits 16-23 | container.go `magic` | §4.1 p. 23; its 92 printed bytes in `TestMagic` |
| File header data: 0x6C bytes, masked, again at the end of the file | container.go `writeContainer`, `maskFileData` | §4.1 pp. 23-24 |
| CRC-32 of the file header data, seed 0, over its own four zero bytes too | container.go | §4.1 p. 24; the function of §2.14.2 pp. 16-18 is the IEEE CRC-32 of Go's hash/crc32 |
| Page checksum: two sums modulo 0xFFF1, taken every 0x15B0 bytes | container.go `pageChecksum` | §4.2 p. 25; equal to Go's hash/adler32 for seed 1 (`TestPageChecksum`) |
| System page: type 0x41630E3B page map, 0x4163003B section map; header of 0x14 bytes, checksum in two stages, a second header with zero sizes after the data; pages start at multiples of 0x20 and the space between them is filled from the number sequence | container.go `systemPage`, `pad` | §4.3 pp. 25-26 |
| Section page map: number and size of each page, first page at 0x100, negative numbers for gaps with four more longs | container.go `openContainer`, `writeContainer` | §4.4 pp. 26-27 |
| Section map: five longs, then descriptions of 0x60 bytes with the name, each followed by 16 bytes a page; numbers from count-1 down to 1, the empty section first as 0; pages of zeros may be missing | container.go `sectionMap`, `readSectionMap`, `section` | §4.5 pp. 27-28 |
| Names, page sizes, which are compressed, their order in the map and in the file | file2004.go `assembleR2004`, container.go `streamOrder` | §4.5 pp. 29-30. Security, VBAProject and AppInfo are left out as optional (§16 p. 93, §19 p. 98), Signature as not written by the ODA |
| Data page header: 0x20 bytes, masked with 0x4164536B xor the file offset, type 0x4163043B, checksum of the data, then of the header with it as the seed | container.go `dataPages`, `maskPageHeader`, `dataPage` | §4.6 pp. 30-31 |
| Pages are stored whole, filled with zeros | container.go `dataPages` | §4.5 p. 28 |
| Compression: opcodes, literal lengths, offsets | lz.go | §4.7 pp. 32-34; its worked lengths and offsets in `TestLzNumbers`. The match finder is this package's own |
| Limits: pages decompress to at most 64 times the file plus 4 MiB, and to no more than MaxFileSize; each page is used once | container.go `maxExpansion` | This package's choice (radlib hostile-input rule) |
| Limits: an object that a block or a polyline lists as its own is listed once and by one owner; vertices, control points, knots and dashes at most half the bytes of the objects plus 65,536 | read.go `claim`, `minVertexBytes` | One owner: §20.4.52 p. 160 and §20.4.16 p. 117, where the handles are hard owners. The number is this package's choice: two equal points in a row take 4 bits |

### Sections

| Item | Code | Source |
|---|---|---|
| Header, Classes: the sentinels, size and CRC of R2000 around the data | file.go `sizedSection` | §9 p. 70, §10.2 pp. 84-85 |
| Classes: highest class number, two zero bytes and a true bit first; each class with its count of objects, version and two unknown longs; eight unknown bytes at the end. `Read` finds the end of the classes by their size alone and does not need the eight bytes | file.go, read.go `readClasses` | §10.1 p. 84, §10.2 pp. 84-85 |
| AcDbObjects: the long 0x0DCA, then the objects | file2004.go | §20 p. 100; the value from Observed |
| Handles: as the R2000 object map, offsets from the start of AcDbObjects | file2004.go | §23.2 p. 243 |
| ObjFreeSpace | file2004.go `freeSpace` | §21.1 p. 241 |
| Template: as in R2000 | file2004.go | §22 p. 242 |
| AuxHeader, 123 bytes | file2004.go `auxHeader` | §27 pp. 259-260; the size is that of the one AutoCAD 2004 writes in R2000 files (see Observed) |
| SummaryInfo, empty | file2004.go `summaryInfo` | §13 pp. 88-89 |
| Preview, without an image | file.go `previewArea` | §14 pp. 90-91, and Observed for its size field |
| FileDepList: no features, no files | file2004.go | §17 p. 95 |
| RevHistory: three zero longs | file2004.go | §18.1 p. 97 |

### Objects

| Item | Code | Source |
|---|---|---|
| CMC: BS 0, BL value, RC flags for two names | bits.go `cmc`, `cmcValue`; bitread.go `cmc` | §2.11 p. 13 |
| ENC, the colour of entities: flags 0x8000 RGB, 0x4000 colour object (a handle in the handle stream), 0x2000 transparency, and the index | bits.go `enc`; bitread.go `enc` | §2.11 p. 13. `Write` uses 0x8000 only |
| True colours of layers and entities, and which entities get one (not index 7) | tables.go, entities.go | drawing.Layer and drawing.Style; as cad/dxf writes groups 62 and 420 |
| Flag for a missing extension dictionary, after the reactor count; then no handle | object.go `noXdict`, `nullXdict` | §20.1 p. 101, §20.4.1 p. 106 |
| No bit nolinks, no previous and next handles | object.go `newEntity` | §20.4.2 p. 107 for the handles. §20.4.1 p. 107 has the bit, "always 1"; AutoCAD writes none (see "R2004 drawings") |
| BLOCK HEADER: count of owned objects, and a hard owner handle for each in place of first and last | tables.go `writeBlockRecord`, `owned`; read.go `blockRecord` | §20.4.52 pp. 158-160 |
| 2D POLYLINE: the same for its vertices. Read and tested only: `Write` makes LWPOLYLINE | entities.go `polyline`; read.go | §20.4.16 pp. 116-117 |
| HATCH: gradient fields first, all zero. `Read` refuses a gradient | entities.go `hatch`; read.go | §20.4.75 p. 188 |
| LAYOUT: no plot view name but a plot view handle, three shade plot values, the count of viewports and a soft pointer to each | tables.go `writeLayout`; layout.go | §20.4.84 pp. 202-204 |
| VIEWPORT: shade plot mode; frozen layers as soft pointers; no VP ENT HDR handle | layout.go | §20.4.38 p. 134 |
| No VP ENT HDR objects and no control object for them | layout.go, header.go | §9 pp. 70-71 and 78: the header's handles of them are in files before R2004 only |
| Header variables: a bit after LIMCHECK, three longs twice, CMC colours, no viewport entity handles, dictionaries for materials and colours, and SORTENTS to PROJECTNAME | header.go; read.go `readHeaderVars` | §9 pp. 70-80; the values from the Autodesk DXF Reference, HEADER ($SORTENTS 127, $INDEXCTL 0, $HIDETEXT 1, $XCLIPFRAME 0, $DIMASSOC 2, $HALOGAP 0, $OBSCOLOR 257 as AutoCAD writes it, $INTERSECTIONCOLOR 257, $OBSLTYPE 0, $INTERSECTIONDISPLAY 0, $PROJECTNAME empty) |
| Handle codes 6, 8, A and C, relative to the object | bitread.go `absolute` | §2.13 pp. 14-15; `Write` does not use them |

### Not answered

The four drawings do not show these. `Read` takes one reading, `Write` does
not depend on any of them.

| Question | Taken here | Why it is open |
|---|---|---|
| Which bits of an ENC with flags are the index (bitread.go) | The low 13, 0x1FFF | §2.11 p. 13 names only the flags. AutoCAD wrote 0x80CD, index 205 |
| An ENC with 0x4000, a colour book, or 0x2000, a transparency (bitread.go) | As §2.11 p. 13, but for the RGB value, which only 0x8000 without 0x4000 has (see "Drawings of AutoCAD 2007 and later") | No such entity in the drawings |
| HATCH with a gradient, VIEWPORT with frozen layers, 2D POLYLINE (read.go) | As the spec; a gradient is refused | None in the drawings |
| What several values mean: 0x28 to 0x4C of the file header data, the unknown values of the header variables, classes and AuxHeader | Written as AutoCAD writes them, but for those below | The same in all four drawings, or not explained by them |

## R2007 (AC1021): the container

From ODA spec chapter 5 (pp. 35-66) and from drawings that AutoCAD saved as
R2007.

| Part | Spec | Code |
|---|---|---|
| File header page, file header data | §5.2 pp. 37-39, §5.2.1 pp. 44-48 | `open2007`, `fileHeader` |
| Page map, section map | §5.2 pp. 39-44 | `open2007`, `readSectionMap` |
| System pages | §5.3 pp. 48-49 | `systemPage` |
| Data pages, page checksum | §5.4 pp. 49-52 | `section`, `checksum2007` |
| Compression | §5.10 pp. 53-57 | `lz7Decompress` |
| CRC random encoding | §5.11 pp. 58-61 | `crcRandom`, `crcDecode` |
| 64-bit CRCs | §5.12 pp. 61-65 | `crc64`, `crcSeed1`, `crcSeed2` |
| Reed-Solomon, interleaving | §5.13 pp. 65-66 | `rsCode`, `deinterleave` |
| The writing half of all of these | the same | container2007_write.go, lz2007_write.go |

Read from the spec in one of several possible ways, and settled by the
drawings (every drawing tried passes every check below):

- §5.10 p. 53: when the first opcode has 2 as its high nibble, the opcode,
  two more bytes and the length byte are passed: four bytes in all.
- §5.10.1 pp. 54-55: a block of more than one byte in the copy table is
  copied by its own line of the table (16 bytes as "8 [8], 8 [0]").
  Copies from the output (§5.10.2) go byte by byte, forward.
- §5.10.2 p. 57: the pseudocode advances the input twice after the first
  opcode of a copy; once is right.
- §5.12 p. 61: the same holds for the byte order of the CRCs: a block of 2
  to 4 bytes is read by its own line, so 8 bytes enter as 6 7 4 5 2 3 0 1,
  the order §5.4.1 spells out for the checksum.
- §5.13: the data bytes come first in a code word. The "factor" of a system
  page is how many times its data is repeated, and the number of code
  words follows from it (§5.3 p. 49); the 3 of the file header page is its
  number of code words.
- §5.3: the seed of the CRCs of a system page is the seed field of the file
  header, decoded (§5.11). The checksum of a data page (§5.4.1) is over the
  data before compression and its seed is CrcSeed.

Checked on reading: the CRC of the file header data (§5.2.1.2), both CRCs
of the page map and of the section map, the CRC and the checksum of every
data page.

Not done by `Read`:

- Reed-Solomon parity is neither checked nor used for correction. The CRCs
  find a damaged page; it is not repaired.
- The CRC of the compressed file header data, the checking sequence and
  the check data at the end of the page (§5.2.1.1.5, §5.2.1.3, §5.2.1.4)
  are not checked.
- The second copies (file header, page map, section map) are not read.
- Encryption (§5.2 p. 44: "still needs to be described").

Observed in the drawings, beyond the spec:

- SectionNameLength counts bytes, with the two zeros at the end, not
  characters.
- A page of AcDb:AcDbObjects can hold more than the "Max size" of the
  section, 0xF800: up to 0x11500 was seen. "Page Size" in a page entry is
  the uncompressed size of the page, except for the last page of a
  section, where it is larger. So the reader bounds a page by the limit on
  the whole file, not by Max size.
- CrcSeed is 0 in every drawing, and the CRCs of the two maps match with
  the decoded seed fields; other values of CrcSeed are untested.
- There is a section AcDb:AppInfoHistory, and a last section with no name,
  no data and no pages.
- The page map is at offset 0 (file offset 0x480) in most files, as in those of
  `Write`; in 3 of 24 it is further on.

### Writing it

What the spec leaves out or has otherwise was worked out from 24 drawings
that AutoCAD saved as R2007. `TestNewerSamples` computes all of it again from
their data and finds the bytes that AutoCAD wrote, but for the exceptions
named here; the strict test reader does so for the files that `Write` makes.

- Reed-Solomon (§5.13 gives the size of the code words and the primitive
  polynomials): byte i of a code word is the coefficient of x^i, the parity
  bytes are the last, and the generator has the roots a^1 to a^(255-k), a
  being x: 16 of them for (255, 239), 4 for (255, 251). All 28,703 code words
  of the data pages, and those of the file headers and the maps, are multiples
  of these generators.
- The padding of §5.11 p. 58, the first 0x80 numbers of the table as bytes,
  fills up the last block of the code words, the rest of each page, and, in
  the file header page, each copy of the block to a multiple of 8. It starts
  from its first byte each time. In the few bytes after the code words of the
  page map, and of 3 of 474 data pages, AutoCAD has other bytes. No checksum
  covers them and nothing says where they are.
- The bytes between the compressed data and the next multiple of 8 are not
  the padding: zeros in some pages, any bytes in others. `Write` has zeros.
- A page with encoding 1 (preview and summary information) holds the data,
  zeros up to a multiple of 8, 4 parity bytes for each 251 bytes, then the
  padding. The last block counts as filled with the padding, which is not
  stored. The page has the "Max size" of the section and 4 bytes for each 251
  of it, rounded up to 0x20.
- §5.11 p. 60 takes a random 64-bit value as two numbers of the table, the low
  half first; AutoCAD has the high half first. The values are used in the
  order: seed of the section map, seed of the page map, the two random numbers
  of the check data, its encoded seed, CrcSeedEncoded, the checking sequence. They follow each other in the table;
  the place of the first is another one in each file (`Write` always starts one
  value after the padding, as §5.11 says), and in the largest drawing the table was used up before.
- §5.2.1.3 and §5.2.1.4 do not say which seed function the two CRCs take: the
  first, `crcSeed1`, for the checking sequence, the second, `crcSeed2`, for the
  compressed file header data.
- The check data is as §5.2.1.1.5 pp. 45-46 says.
- The second file header page is the same bytes as the first and the last page
  of the file.

Different in the files of AutoCAD, and harmless:

- The random seed is another one in each file. `Write` has one, so that the
  same drawing gives the same bytes; the seed is stored in the file header.
- Page numbers are not all in a row in AutoCAD's files, as pages of an earlier
  save are left out. The number of pages and the highest number are stored
  apart, and are the same here.
- The "Page Size" of the last page of a section varies there; here it is the
  "Max size" always.
- The compression finds other matches. The sizes are about the same.

## Other sources

| Item | Code | Source |
|---|---|---|
| Standard lineweight list | lineweight.go | cad/drawing `Lineweights` (Autodesk DXF Reference group 370 values) |
| SHA-256 | file.go | Go standard library crypto/sha256 |
| Temporary file and rename in WriteFile | dwg.go | Go standard library os.CreateTemp, os.Rename |

## Observed (drawings saved by AutoCAD 2004)

On 2026-12-23 the project's owner opened two DXF files made with cad/dxf in AutoCAD
2004 and saved each as an AutoCAD 2000 (R2000) drawing: one line, and
a drawing with every lineweight, layer state, entity type and a TrueType
style. The bytes AutoCAD wrote were decoded with a field dump built on this
package's reader (not kept in the repository) and compared with what `Write` makes
of the same drawings. Every object in both files decodes to the exact
end its RL gives. No other program's code or output was used. The two
files are not in the repository; observed_test.go holds the short byte
strings.

Before this, every file of `Write` that was tried crashed AutoCAD 2004
(access violation on open); the default text style alone is enough. The
files made after it open in AutoCAD 2004 without a message (the owner,
2026-12-23: one line, a drawing with every entity, and one of 3,060
entities). With only the code page corrected the crash was gone, but
AutoCAD reported one error on opening and showed no line.

| Item | What AutoCAD writes | Code |
|---|---|---|
| Code page in a 1000 item of extended data (§28 p. 261 gives an RS) | Big-endian: 00 1E for page 30. Little-endian crashes AutoCAD 2004 | object.go `eedString`; `TestStyleEEDObserved` |
| STYLE TrueType item (1000 family name or the spec's 1001 font file) | 1000 with the family name, then the 1071 flags | tables.go `writeStyle` |
| Layer flags | 1008 for a visible layer, 1010 off, 1009 frozen, 1016 locked, 992 not plotted (default weight): bit 2 is off | tables.go `writeLayer`; `TestObjectsObserved` |
| LAYER trailing "Unknown handle" (p. 162) | None | tables.go `writeLayer` |
| DIMSTYLE control object | One more RC, 0, after the count | tables.go `control`; `TestObjectsObserved` |
| Reactors of dictionary entries | Mixed: the dictionaries, DICTIONARYVARs and XRECORDs it adds have the dictionary as their one reactor, a soft pointer after the owner; the entries that came from the DXF (layouts, MLINESTYLE, placeholder, some dictionaries) have none. `Write` gives it to every entry, because without it AUDIT in AutoCAD 2004 reports "Dictionary Reactor Missing" for each entry (12 errors, the only ones it found in two files); with it AUDIT finds none | object.go `newDictObject`; `strictCommon` in every written file |
| Type of HATCH | Fixed, 0x4E | object.go `typeHatch`; `TestObjectsObserved` |
| Classes ACDBDICTIONARYWDFLT, ACDBPLACEHOLDER, LAYOUT | Class-based, with the names used here | file.go `classDefs` |
| MLINESTYLE element linetype index for BYLAYER | 32767 | tables.go `writeMlinestyle` |
| Lineweight codes (entity RC, layer 0x03E0) | Index into the standard list, 0 to 23; 29 ByLayer, 30 ByBlock, 31 Default | lineweight.go |
| CRC seed of the object map sections and the classes section | 0xC0C1 over size and data | file.go `assemble`, `sizedSection` |
| Size in a preview area without images | The bytes after the size up to the end sentinel, so 1 | file.go `assemble` |
| Start of the offsets in the second and later object map sections | 0/0 again. Not from a file AutoCAD saved: of two files `Write` made of one drawing (3,060 entities, 4 sections), AutoCAD 2004 opened the one that starts again and stopped with an internal error (eFilerError) on the one that goes on from the section before | file.go `assemble`, read.go `objectMap`; `TestObjectMapSections` |
| Handle offsets in the object map (§23.1) | Modular chars without a sign: 107 is the one byte 6B, whose 0x40 bit §2.6 calls a sign. `Read` takes them so; `Write` never sets that bit in the last byte, which reads the same both ways | bitread.go `readUMC`; `TestReadUMC` |
| Between classes and objects | One long, 0x0DCA | file.go `assemble` |
| Locator 3, the unknown section (§25) | 0, 0; no such section | file.go `assemble` |
| Second file header (§26) | Present: a bit stream; the size counts itself, the CRC and eight bytes after it; CRC seed 0xC0C1 over size and data; locators 3 and 4 are 0, 0; 14 handles | file.go `secondHeader`; `TestSecondHeaderObserved` |

A third drawing, of 12 sheets, came the same way: cad/dxf's DXF, opened
in AutoCAD 2004 and saved as R2000 (the owner, 2026-12-23). It shows how
sheets are stored:

| Item | What AutoCAD writes | Code |
|---|---|---|
| Block control entries | Counted (soft owner): the records of the sheets after the first. *Model_Space and the first sheet follow as hard owners | file.go `build`; `TestSheetsObserved` |
| Names | Every sheet's block record is *Paper_Space, without a number; the BLOCK entities are *Paper_Space, *Paper_Space0, *Paper_Space1 and so on | layout.go `writeSheets`; `TestSheetsObserved` |
| Entity mode of BLOCK, ENDBLK and VIEWPORT | The first sheet: 1, no owner. The others: 0, with the block record as owner | layout.go `writeSheets`; `TestSheetsObserved` |
| VIEWPORT data | 1018 bits, two of them in `TestViewportObserved` | layout.go `writeViewport` |
| VP ENT HDR | Three in the control object: one that is off and has no viewport, then one for each viewport of the first sheet, linked by their next handle. The header's current viewport header is the second. The other sheets' viewports have none | layout.go `writeSheets`; `TestSheetsObserved` |
| LAYOUT of a sheet | Last viewport: the one that shows the model. (The first sheet's was its own viewport, and its limits and extents came from the header, which the DXF did not give) | tables.go `writeLayout` |
| Layer Defpoints | Flags 992: not plotted | tables.go `writeLayer`; `TestSheetsObserved` |
| Order of the layout dictionary | By name: Page 1, Page 10, Page 2 | layout.go `tabEntries`; `TestSheetsObserved` |
| Upper and lower case in that order | Names are compared in lower case, so `_` comes before the letters. Seen in 68 drawings in the formats of 2000 and 2004: none of their 919 dictionaries of two entries or more contradicts lower case, and 68 contradict upper case (`ACDB_RECOMPOSE_DATA` stands before `AcDbVariableDictionary`). A 69th drawing follows neither order and is left out. At least 65 of them were saved in the older format by a later AutoCAD, which adds `ACDB_RECOMPOSE_DATA`. No file shows where a name stored with `\U+` goes; it is sorted by its characters | layout.go `tabEntries`; `TestSheetOrder` |

`Write` differs from that file in these, without an effect seen: AutoCAD
gives every VIEWPORT and LAYOUT an extension dictionary, the layouts of
the sheets after the first the orthographic view type 1 (here 0).

PSLTSCALE is 0 in the header and in the layout flags (bit 1, DXF Reference,
LAYOUT, group 70) of every sheet, and 1 in those of Model. The R14 dump has 1
in the header. cad/dxf's 12-sheet file had 0 in its header and 1 in every
LAYOUT; AutoCAD saved it with 0 for the first sheet, which was current, and 1
for the others, so each sheet has its own.

A file of 12 sheets that `Write` made after this opens in AutoCAD 2004
with each page on its own tab, and AUDIT finds 0 errors in it and in
cad/dxf's file of the same drawing (the owner, 2026-12-23).

AUDIT of that DXF had reported a sheet's own viewport on another layer than
0 ("Paperspace vport layer"), so `Write` puts it on 0.

AutoCAD also writes these, which `Write` does not in R2000: a sixth locator
with the auxiliary header, a maintenance version in the file header, and
LWPOLYLINE for polylines. The eight bytes after the second header's CRC
differ from file to file; what they hold is not known and `Write` writes
zeros.

### R2004 drawings

On 2026-12-24 four drawings came the same way: cad/dxf's DXF files opened in
AutoCAD 2004 and saved as AutoCAD 2004 (R2004) drawings. They hold one line;
layers with every weight, state, linetype and colour; every entity `Write`
stores, with two sheets and text styles; and 3,301 entities. In all four every page
checksum and CRC is right, every object decodes to the exact end its RL gives,
in its data and its handles, and every handle names an object. The files are
not in the repository; `TestSamples` checks this when DWG_SAMPLES names their
directory, and TestR2004Observed holds short values.

`Read` gives what cad/dxf's Read gives for the DXF files, but for what AutoCAD
works out itself: the extents (of what is drawn, not of the header it was
given), the start of aligned text and the width factor of fitted text (from the
font), the index beside the true colour of an entity (205 where the DXF
file had 193), and the font file of a bold style (arialbd.ttf, not arial.ttf), which
the writers have named the same way since. A
width factor that a DXF file leaves out reads as 1.

What the spec leaves open or has otherwise:

| Item | What AutoCAD writes | Code |
|---|---|---|
| First byte of a CMC's value (§2.11 p. 13 only says "RGB value") | C0 ByLayer, C1 ByBlock, C2 RGB, C3 index in the last byte | bits.go `aciValue`, `rgbValue` |
| RGB value of an ENC (§2.11 p. 13 has a BS) | BL with the first byte C2; the index stays in the low bits beside the flag 0x8000 | bits.go `enc` |
| Offset of a compressed copy (§4.7 pp. 32-34) | One less than the distance | lz.go |
| Far copies 0x10-0x1F of a compressed page (§4.7 p. 32) | The low three bits + 2 are the length, or a long length follows if they are 0. The bit 0x08 adds 0x4000 to the offset. The spec takes four bits as the length. Only the section map of a large file is long enough to need that bit: in a drawing of 10 MB in the 2018 format it has 30 such copies, 0x18, 0x1A, 0x1B and 0x1C, and has the size that its header gives, with 2,489 right pages, only when it is read this way | lz.go |
| End of compressed data | 0x11, then two zero bytes, on every page | lz.go `lzCompress` |
| Literal length byte 0x0F (§4.7 p. 33) | 18 | lz.go |
| Compressed page of zeros | Not written, as §4.5 p. 27 has it: the revision history has no page | container.go `dataPages` |
| Byte 0x0C of the file header; 0x0B and 0x12 (§4.1 p. 22) | 3; 0 and 0 | container.go `writeContainer` |
| Bytes 0xEC-0xFF of the file header | The end of the number sequence, from its byte 0xEC | container.go |
| Space between pages (§4.3 p. 26) | The number sequence from its start, each time | container.go `pad` |
| Section page map (§4.4 pp. 26-27) | Lists itself last, with the size of the section map's page, which is more than it takes, so that it can reach past the end of the file. One page number before the two system pages is left out | container.go `writeContainer`, `openContainer` |
| 0x28 and 0x2C of the file header data (§4.1 p. 24) | The number of the page map, and its listed end, counted from 0x100 | container.go |
| 0x34, the second copy of the file header data | Its place in the file, right after the page map without a fill | container.go |
| 0x40 and 0x60, page amount and array size | All pages listed; the last number | container.go |
| Unknown long of a section description (§4.5 p. 28) | 1 | container.go `sectionMap` |
| 0x04 of a data page's header (§4.6 p. 31) | The number of its section | container.go `dataPages` |
| Page size of SummaryInfo (§13 p. 88 has 0x100) | 0x80 | file2004.go |
| Strings of SummaryInfo (§13 p. 88) | The length counts the zero at the end | file2004.go `summaryInfo` |
| Offset of the objects in ObjFreeSpace (§21.1 p. 241) | 0 | file2004.go `freeSpace` |
| AuxHeader (§27 pp. 259-260) | 123 bytes; 0x206 and 0x23F0 twice at the places where the spec has 5 and 0x893 | file2004.go `auxHeader` |
| Classes (§10.2 p. 85) | Dwg version 22, maintenance version 42; eight zero bytes after the end sentinel | file2004.go, file.go |
| Types of LAYOUT and ACDBPLACEHOLDER | Fixed, 0x52 and 0x50, though both classes are listed with their counts; ACDBDICTIONARYWDFLT is 500 | file.go `classType` |
| Entities: nolinks (§20.4.1 p. 107) | No such bit | object.go `newEntity` |
| LWPOLYLINE flags (§20.4.85 pp. 204-205) | 0x110 for an open polyline and 0x310 for a closed one, both with bulges: 512 is closed, 256 the linetype that runs on (as DXF flag 128) | entities.go, read.go `lwpolyline` |
| LAYOUT (§20.4.84 pp. 202-204) | The count of viewports is a BL, not an RL; the first sheet lists its own, the others none; shade plot values 0, 2 and 300 | tables.go `writeLayout` |
| Null clip boundary of a VIEWPORT (§20.4.38 p. 134) | Code 5, as in R2000 | layout.go |
| DIMSTYLE: DIMCLRD, DIMCLRE, DIMCLRT (§20.4.68 p. 181 has BS); its control object | CMC; one more byte 0, as in R2000 | tables.go |
| Dictionaries of materials and colours (header) | ACAD_MATERIAL and ACAD_COLOR in the root dictionary, both empty | file.go `build` |
| Header variables | The first unknown BL is 0 (§9 p. 70 has 24); OBSCUREDCOLOR 257 | header.go |
| Size of an object map section (§23.1 p. 243: at most 2032) | 2032 and 2033: it seems to end a section with the entry that reaches 2032 | read.go `maxMapSection`; `Write` keeps to 2032 |

`Write` differs from those files in these. None can be seen to matter to a
reader that follows the spec, but AutoCAD has not confirmed it:

| Part | AutoCAD | `Write` |
|---|---|---|
| Preview | Two pictures | The empty form of the spec, as in its R2000 files |
| FileDepList | The fonts and the plotter configuration the drawing needs | No entries |
| Dates, GUIDs, editing time, HANDSEED copy | Of the session | Fixed or derived, so that output is deterministic |
| Header values: an unknown text and ten unknown numbers | The text m; six numbers that are the same in all four files and may name the installation, and four that differ from file to file | Empty and zeros, the spec's defaults |
| Header settings (PSLTSCALE, SKPOLY, MIRRTEXT, MAXACTVP, fillets and chamfers) | Its own defaults for a new drawing | Those of the R2000 files, which AutoCAD 2004 opens |
| Objects count in ObjFreeSpace | 5 or 10 more than the object map | The count of the object map |
| Order of the objects, relative handles, compression | Its own; codes A and C too; other copies | By handle; absolute codes. All forms the spec has |
| Layouts and view (extents and limits of the unused sheet, printer None, orthographic type, flags, view size) | Reset or taken from the window | Taken from the drawing, as in R2000 |
| VPORT control | An empty entry of a deleted view beside the active one | The active one |
| Active VPORT, last viewport of a sheet | UCS per viewport is set; the sheet's own viewport | Not set; the model's view, as in R2000 |
| DIMSTYLE | No text style | Standard |
| TEXT | An alignment point of 0,0 also where none applies | Left out by its flag, as the spec has it. The start of aligned text and the width factor of fitted text are worked out as AutoCAD does, see textstart.go: AutoCAD draws from the stored ones, and a file that had the alignment point as the start showed all such text starting there. The four texts AutoCAD placed give a height of 1466 units for the capitals of Arial, where the em is 2048, and the sum of the advance widths without kerning, to 0.002 units of the drawing (`TestAlignedText`). The widths are those of Liberation Sans, which is made to match Arial. Where top, bottom and middle put the baseline is taken from the DXF Reference and the font; only the middle beside a horizontal centre was seen, and that the alignment "middle" (4) is half the height up is a guess |
| Characters outside ASCII | Its code page's bytes where it has them | \U+XXXX escapes |
| Names | STANDARD for the multiline style | Standard |

### Drawings of AutoCAD 2007 and later

On 2026-12-24 `Read` was tried on 101 public drawings in the formats AC1021 (24), AC1024 (12),
AC1027 (30) and AC1032 (35), each of which names AutoCAD as what saved it; 58 have a DXF
file beside them. The files are not in the repository. `TestNewerSamples` checks them when
DWG_SAMPLES_NEWER names their directory: the object map, every CRC, and every object of a type
this package knows, in all blocks, which must end exactly where its data,
strings and handles do. What `Read` decodes is compared, entity by entity, with cad/dxf's Read of the
DXF file. All 58 agree, but for: the extents, a width factor that the DXF file
leaves out, upper and lower case in a font file's name, the index beside a true colour, and
spaces at the end of a linetype's description. For this the test leaves out the
entities that `Read` refuses; `Read` itself stops at one of them in 64 of the 101
(MTEXT in 14, INSERT in 11, a linear dimension in 7, LEADER, POINT and XLINE
in 4 each, a HATCH with a gradient in 4). With `SkipUnsupported` it reads all 101, and what
it keeps then is, entity by entity and in the same order, all that cad/dxf's Read
keeps of the 58 DXF files, but for four copies of a spline with a fit tolerance (below). It has 4
POLYLINEs more, which cad/dxf reads with `Expand` only; there they are the same.

The structures are those of the spec's R2007+, R2010+, R2013+ and R2018+ items
in the sections cited above, and:

| Item | Code | Source |
|---|---|---|
| Strings in a stream of their own before the handles: the last bit says that there is one, before it a 16-bit size, with 0x8000 another 16 bits for the high part | wide.go `splitStrings` | §20.1 p. 101; the size counts bits |
| Objects: MS size, unsigned MC with the bits of the handle stream, OT type | read.go `readObject`; bitread.go `ot` | §20.1 p. 100, §2.12 pp. 13-14 |
| Strings of 16-bit characters (TU) | bitread.go `utf16` | §2 p. 6. \U+XXXX escapes in them are expanded too, as cad/dxf does |

What the spec leaves open or has otherwise:

| Item | What the files hold | Code |
|---|---|---|
| Container | From R2010 on that of R2004, unchanged; byte 0x0B of the file header is the maintenance version. R2007 has its own, see "R2007 (AC1021): the container" | container.go, container2007.go |
| Header and classes sections | The size is two longs from maintenance version 4 on and in R2018, the second 0, and the CRC covers both; in R2007 it is one long, whatever the maintenance version. The data start with a long, the count of bits up to the handles, itself included (the spec has it for R2007 only) | read.go `sentinelSection`; wide.go `wideSection` |
| Header variables | MENUNAME is among the strings (the spec: up to R2004 only); HANDSEED stays in the data; the four last unknown shorts follow the handles, with other values in every file | read.go `readHeaderVars`; header.go |
| BLOCK HEADER of an external reference | No count of owned objects, though the spec has it for all (two blocks of one R2007 drawing) | read.go `blockRecord`; verify_test.go |
| BLL (§2.4 p. 8) | Three bits for the count of bytes, always | bitread.go `bll` |
| Classes (§10.2 p. 85) | The two versions of a class are BL, not BS | read.go `readClasses` |
| Entries of tables | No xrefindex; name, 64-flag and xref-dependent bit | read.go `tableEntry` |
| CRC and size of an object | The size does not count the MC, the CRC does | read.go `readObject` |
| LAYER | The handle of the material stands between plot style and linetype; from R2013 on a null handle more at the end | read.go `toDrawing` |
| STYLE flags (§20.4.56 p. 163) | The first bit is "shape file", the second "vertical": the spec has them the other way round | read.go `toDrawing` |
| LTYPE | The area for texts, 512 bytes, only if a dash has a text (flag 2) | read.go `toDrawing` |
| ENC with 0x4000, a colour object | No RGB value follows, though 0x8000 is set too. The object, of the class DBCOLOR, holds a CMC with the value and two names | bitread.go `enc`; read.go `bookColor` |
| SPLINE from R2013 on | The scenario is always 1, and the knot parameter 15 without fit points, which `Write` has too; there are fit points if bit 1 of the flags is set and the knot parameter is not 15 | read.go `entity` |
| SPLINE scenario 2: BL degree, BD fit tolerance, 3BD start and end tangent, BL points, 3BD points. The control points are not in the file | read.go `entity`, fitspline.go: the cubic through the points with a continuous second derivative; the knots are the distances between points (knot parameter 0), their square roots (1) or 1 apart (2); the tangents are derivatives, and a zero one leaves the end without curvature | §20.4.40 pp. 136-138 for the fields. The curve: ten splines, whose control points in the DXF files beside them agree to 0.01, but for four copies of one with a tolerance of 1, where they are up to 1.2 off. Square roots, and closed splines, not seen in a sample |
| LWPOLYLINE flag 1024 | From R2010 on a count of numbers for the vertices after that of the bulges, and the numbers after the bulges | read.go `lwpolyline` |
| Control objects | Null handles among the entries, of deleted ones. The extra byte of the DIMSTYLE control is the count of handles that follow the entries | read.go `toDrawing`; verify_test.go |
| SEQEND | Some have a null handle more at the end, which nothing announces | read.go `done` |
| OLE2FRAME 0x4A and OLEFRAME 0x2B | Entities (§20.3 p. 105 lists the numbers but not what they are) | read.go `isEntity` |

The flags of STYLE, null entries, the colour object and the BL of the class versions hold for
R2000 and R2004 files too, as far as these have them: newer versions of AutoCAD write them
there. That and the following was seen in such files, which are not in the repository; each has
a test in forms_test.go.

| Item | What the files hold | Code |
|---|---|---|
| Strings of R2000 and R2004 files saved by AutoCAD 2016 and later | A zero byte at the end, which the length counts | bitread.go `trimZero` |
| Table entries | Some name an object that the file does not have (an R2018 file that AutoCAD opens) | read.go `noEntry` |
| Lineweight code 28 of an entity | No group 370 in DXF, so ByLayer | lineweight.go `lwCodeNone` |
| Extrusions | Such as 0,0,1.0000000000000002, for 0,0,1 in DXF | read.go `upright` |
| The byte after the RGB value of a gradient colour (§20.4.75 p. 188, "ignored") | Flags for the names of the colour and its book, which follow, as in a CMC | read.go `hatch` |

### Writing R2007 to R2018

`Write` makes these versions since 0.6. **No AutoCAD has opened such a file**: none
newer than 2004 is at hand. Instead every section, header variable, class,
dictionary and object that `Write` makes was compared, field by field, with those of
97 of the drawings above. What the spec leaves out or has otherwise:

| Item | What AutoCAD writes, and `Write` too | Code |
|---|---|---|
| File header, 0x0B, 0x11, 0x12 | Maintenance version of the file; version and maintenance version of the application. `Write` has the last ones seen of the AutoCAD that the format is named after: 1, 27.1 (R2007), 6, 29.6 (R2010), 8, 31.8 (R2013), 0, 33.0 (R2018) | file2004.go `versionBytes` |
| File header, 0x16, 0x17 | The version and maintenance version of the application again, up to R2013 | the same |
| Hashes, page sizes and encodings of the sections of R2007 | As §5.2 pp. 41-44, which the drawings follow | container2007_write.go `layouts2007` |
| AcDb:SummaryInfo | The empty strings are a length of 1 and a zero of two bytes | file2004.go `summaryInfo` |
| AcDb:Template | The description is such a string, not a length of 0 | file.go |
| AcDb:RevHistory | Four longs, 0, 0, 1, 0 | file2004.go `revHistory` |
| AcDb:ObjFreeSpace | From R2010 on every number has twice the size, and the offset of the objects is gone: 89 bytes | file2004.go `freeSpace` |
| AcDb:AuxHeader | Three times a version and a maintenance version: that in the file header, then twice that of an earlier program (22, 46 in most, perhaps from a template). `Write` has the same one in all three. The four "unknown" shorts belong to the last two and look like the versions and builds of Windows: 4 and 0x565 (1381) with 22, 46, 0x206 and 0x23F0 (9200) or 0x106 and 0x1DB1 (7601) with 27 to 31, zeros with 33. `Write` has the pair of R2004, 0x206 and 0x23F0, twice, and zeros in R2018, where each of the three maintenance versions is a long: 129 bytes | file2004.go `auxHeader` |
| Header variables | The first unknown string is "m". MAXACTVP is 64. CMATERIAL is the material "ByLayer". XCLIPFRAME is 0 and SOLIDHIST 1 in the drawings that AutoCAD 2007 and 2010 saved (the spec: 0 or 1 only before R2010), 2 and 0 in nearly all that later releases saved, in older formats too: `Write` has the first up to R2010 and the second from R2013 on. The other values of CAMERADISPLAY to CSHADOW are the same in every file, but for PSOLWIDTH and PSOLHEIGHT, 0.25 and 4 or 5 and 80 | header.go; wide_write.go `viewVars` |
| Classes | MATERIAL and VISUALSTYLE too; their DWG version and maintenance version are 23, 14 and 26, 0 | file.go `classDefs` |
| MATERIAL | The dictionary ACAD_MATERIAL holds ByBlock, ByLayer and Global. The spec does not describe the object: its fields are those of the DXF Reference, in the order and with the bit codes that fit the drawings. Every layer has Global | wide_styles.go `material`; tables.go |
| VISUALSTYLE | The dictionary ACAD_VISUALSTYLE and the style 2dWireframe, decoded in the same way; the active VPORT and the VIEWPORTs name it. From R2010 on each value is followed by a short of 1. The last 71 bits of the form from R2013 on were not taken apart. They have one of two values, the same for 98 in 100 styles, 2dWireframe among them, and are written as they are | wide_styles.go `visualStyle` |
| DICTIONARY | The entries are in the order of their names in lower case, so that `_` comes before letters: all 1,151 dictionaries of two entries or more. `Write` sorts so in every version | layout.go `tabEntries`; verify_test.go |
| VPORT | Grid flags 3. The handles are external reference block, background, visual style, sun, named UCS, base UCS, as in §20.4.64 | tables.go `writeVport` |
| VIEWPORT | The background and shade plot handles are soft pointers, the sun is a hard owner | layout.go `writeViewport` |

The bits of ByBlock, ByLayer and 2dWireframe are those of most of the drawings:
ByLayer is the same in 11 of 12 (R2010), 26 of 30 (R2013) and 26 of 33 (R2018),
and 2dWireframe in 15 of 22 (R2007), 9 of 12, 24 of 30 and 27 of 32.

Different from AutoCAD's files, and why it is harmless:

| Difference | Why |
|---|---|
| No AcDb:AppInfo and AcDb:AppInfoHistory | They say which program wrote the file; AutoCAD's says that Autodesk did. The spec has it as optional (§16 p. 93), and R2004 files without it open in AutoCAD 2004. All 101 drawings have it, so this is the least usual thing about the files |
| No AcDb:FileDepList | 73 of the 101 drawings are without it, and none has an empty one |
| No AcDb:AcDsPrototype_1b (from R2013 on) | It holds data of objects such as 3D solids. A bit in each object says whether it has some there, and none has. 2 of the 30 R2013 and 2 of the 35 R2018 drawings are without it too |
| No AcDb:XrefManifest | About half of the drawings are without it. There are no external references |
| No section AcDb:Security, AcDb:VBAProject, AcDb:Signature | As in R2004 |
| One visual style; AutoCAD has about 24 | The others are named by nothing in the file |
| No dictionaries for multileader and table styles, scales, detail and section views; no extension dictionaries | Nothing in the file names them, and the drawing model has no such objects |
| The material Global has maps at a scale of 1 | AutoCAD's have 0.0008 or 0.0208 there, by the units; no map has a file, so nothing is scaled |
| PSOLWIDTH and PSOLHEIGHT are 0.25 and 4 for every unit | The size of new 3D walls; many metric drawings have 5 and 80 |
| Header variables: SKPOLY and MIRRTEXT 1, FILLETRAD and CHAMFERA to C as in R2000, LWDISPLAY on, CMLSTYLE "Standard" | Settings of the drawing, which the user can change; the same as in the R2000 and R2004 files of this package |
| The four unknown shorts at the end of the header are 0; so is each unknown double of the drawings that differs from file to file | They look like leftovers of the session: no two drawings have the same |
| Dates, GUIDs, extents, HANDSEED | Of the drawing. Dates and GUIDs are made from nothing but the drawing |
| The ambient light of a VPORT or VIEWPORT is colour index 250, not the RGB 333333 | The same grey, which only 3D views with lights show |
| Maintenance versions 0 to 3 are not written | Files of R2010 and R2013 with those have a shorter size in the header and classes sections; `Read` takes them, and a test makes them |

### Entities out of the XY plane, and what else SkipUnsupported reads

The files hold about 15,000 such entities, most of them lines with a Z. All of them,
in every block, decode to the exact end of their data, strings and handles.

| Item | Code | Source |
|---|---|---|
| From an extrusion to the world: the arbitrary axis algorithm, and which types store their points so | cad/internal/ocs; read.go `project` | Autodesk's public DXF Reference, "Object Coordinate Systems (OCS)" and "Arbitrary Axis Algorithm"; as cad/dxf |
| LINE: the Zs, start as RD and end as DD, after the Ys if the first bit is 0. World coordinates | read.go `entity` | §20.4.21 p. 120 |
| CIRCLE, ARC: the centre's Z is the height; ELLIPSE: world coordinates | read.go `entity` | §20.4.20 pp. 119-120, §20.4.18 p. 118, §20.4.39 p. 136; the DXF Reference |
| TEXT, 2D POLYLINE, LWPOLYLINE, HATCH: the elevation. The Z of a 2D VERTEX does not count | read.go `text`, `polyline`, `lwpolyline`, `hatch` | §20.4.3 p. 108, §20.4.16 p. 116, §20.4.11 p. 114, §20.4.85 p. 204, §20.4.75 p. 188 |
| HATCH: colours of a gradient, lines of a pattern, pixel size if a path has the flag 4, seed points, and handles of source objects after the common ones | read.go `hatch`, `skipPattern` | §20.4.75 pp. 188-191 |

The names that `ReadOptions.Skipped` counts by are those of the types in §20.3
pp. 104-105 and of the classes in the file; for the fixed types they are the entity names
of Autodesk's DXF Reference.

### What Expand reads

All entities in all blocks of the 101 drawings and of the four of R2004 decode
to the exact end of their data, strings and handles. With `Expand` the 62 that have a DXF
file beside them give, entity by entity and in the same order, what
cad/dxf's Read gives with its `Expand`, but for: five LEADERs (below), four MTEXTs
in tables, whose drawn height the DXF file does not have, four aligned or fitted
texts, four copies of a spline with a fit tolerance, and the names of 25 proxy
objects in `Skipped`. No R2000 file with these objects was at hand: there the code
follows the spec alone.

| Item | Code | Source |
|---|---|---|
| INSERT, MINSERT, ATTRIB, ATTDEF, 3D POLYLINE and VERTEX, SOLID, TRACE, 3DFACE, POINT, the DIMENSIONs, LEADER, MTEXT, ACAD_TABLE, HATCH edges: the fields | expand.go | Their items in §20.4 (the page is at each function), but for the rows below |
| MTEXT: the scale of the background is a BD, where §20.4.46 p. 149 has a BL. | expand.go `mtext` | Drawings with a background, of 2007 to 2018: only so does the text end where its object does |
| How they show: scales, arrays, ByBlock, layer 0, lines of MTEXT | cad/internal/expand | Autodesk's public DXF Reference; as cad/dxf |
| INSERT, MINSERT, ACAD_TABLE from R2004 on: the count of attributes | expand.go `insert` | Only there if the bit "has ATTRIBs" is set; the spec has it always |
| LEADER from R2010 on | expand.go `entity` | No box height and width, which the spec has in all versions |
| LEADER: the hook, the short last line beside the text | not read | Not in the DWG file: the DXF files have one point more, an arrow size from the end |
| MTEXT in R2018 | expand.go `mtext` | The bit that the spec calls "annotative" is 1 when it is not: then the repeated fields and columns follow |
| ATTRIB, ATTDEF of several lines in R2018 | expand.go `embedded` | An MTEXT from its entity mode on; its handles follow that of the text style |
| ACAD_TABLE from R2010 on | expand.go `insert` | Starts with the fields of an INSERT, then the block's handle; the direction is that of the rotation. No table in the drawings is turned |
| Names of anonymous blocks | expand.go `blockKey` | `*T` and `*D` without a number, so blocks go by handle |

## Not settled

Only AutoCAD 2004 has opened the files, those of R2000 and R2004; it cannot open
later ones. Checks during development that
are not unit tests: the header section CRC of the R14 dump (§9
pp. 80-83; seed 0xC0C1 over the size field and data gives the stored
0x275B) and the full R14 header decode.
