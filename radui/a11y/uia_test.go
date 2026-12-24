package a11y

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"
)

// goldenVtables is typed from the Windows SDK's uiautomationcore
// interface definitions, independently of the method table in
// uiacom.go: each interface's IID, then its methods after IUnknown's
// three, in vtable order, with the number of argument words (this
// included) on 386, amd64 and arm64. A * marks a slot that needs an
// assembly trampoline on that architecture (UIA_DESIGN.md section
// 10.1). A swapped slot, a wrong IID or a wrong 386 word count crashes a
// screen reader instead of failing a test, so this table is the guard.
const goldenVtables = `
IUnknown 00000000-0000-0000-c000-000000000046
	QueryInterface 3 3 3
	AddRef 1 1 1
	Release 1 1 1
IRawElementProviderSimple d6dd68d1-86fd-4332-8666-9abedea2d24c
	get_ProviderOptions 2 2 2
	GetPatternProvider 3 3 3
	GetPropertyValue 3 3 3
	get_HostRawElementProvider 2 2 2
IRawElementProviderFragment f7063da8-8359-439c-9297-bbc5299a7d87
	Navigate 3 3 3
	GetRuntimeId 2 2 2
	get_BoundingRectangle 2 2 2
	GetEmbeddedFragmentRoots 2 2 2
	SetFocus 1 1 1
	get_FragmentRoot 2 2 2
IRawElementProviderFragmentRoot 620ce2a5-ab8f-40a9-86cb-de3c75599b58
	ElementProviderFromPoint 6 4* 4*
	GetFocus 2 2 2
IInvokeProvider 54fcb24b-e18e-47a2-b4d3-eccbe77599a2
	Invoke 1 1 1
IToggleProvider 56d00bd0-c4f4-433c-a836-1a52a57e0892
	Toggle 1 1 1
	get_ToggleState 2 2 2
IValueProvider c7935180-6fb3-4201-b174-7df73adbf64a
	SetValue 2 2 2
	get_Value 2 2 2
	get_IsReadOnly 2 2 2
IRangeValueProvider 36dc7aef-33e6-4691-afe1-2be7274b3d33
	SetValue 3 2* 2*
	get_Value 2 2 2
	get_IsReadOnly 2 2 2
	get_Maximum 2 2 2
	get_Minimum 2 2 2
	get_LargeChange 2 2 2
	get_SmallChange 2 2 2
IExpandCollapseProvider d847d3a5-cab0-4a98-8c32-ecb45c59ad24
	Expand 1 1 1
	Collapse 1 1 1
	get_ExpandCollapseState 2 2 2
ISelectionItemProvider 2acad808-b2d4-452d-a407-91ff1ad167b2
	Select 1 1 1
	AddToSelection 1 1 1
	RemoveFromSelection 1 1 1
	get_IsSelected 2 2 2
	get_SelectionContainer 2 2 2
ISelectionProvider fb8b03af-3bdf-48d4-bd36-1a65793be168
	GetSelection 2 2 2
	get_CanSelectMultiple 2 2 2
	get_IsSelectionRequired 2 2 2
ITextProvider 3589c92c-63f3-4367-99bb-ada653b77cf2
	GetSelection 2 2 2
	GetVisibleRanges 2 2 2
	RangeFromChild 3 3 3
	RangeFromPoint 6 3 4*
	get_DocumentRange 2 2 2
	get_SupportedTextSelection 2 2 2
ITextRangeProvider 5347ad7b-c355-46f8-aff5-909033582f63
	Clone 2 2 2
	Compare 3 3 3
	CompareEndpoints 5 5 5
	ExpandToEnclosingUnit 2 2 2
	FindAttribute 8 5 5
	FindText 5 5 5
	GetAttributeValue 3 3 3
	GetBoundingRectangles 2 2 2
	GetEnclosingElement 2 2 2
	GetText 3 3 3
	Move 4 4 4
	MoveEndpointByUnit 5 5 5
	MoveEndpointByRange 4 4 4
	Select 1 1 1
	AddToSelection 1 1 1
	RemoveFromSelection 1 1 1
	ScrollIntoView 2 2 2
	GetChildren 2 2 2
IScrollProvider b38b8077-1fc3-42a5-8cae-d40c2215055a
	Scroll 3 3 3
	SetScrollPercent 5 3* 3*
	get_HorizontalScrollPercent 2 2 2
	get_VerticalScrollPercent 2 2 2
	get_HorizontalViewSize 2 2 2
	get_VerticalViewSize 2 2 2
	get_HorizontallyScrollable 2 2 2
	get_VerticallyScrollable 2 2 2
IScrollItemProvider 2360c714-4bf1-4b26-ba65-9b21316127eb
	ScrollIntoView 1 1 1
IGridProvider b17d6187-0907-464b-a168-0ef17a1572b1
	GetItem 4 4 4
	get_RowCount 2 2 2
	get_ColumnCount 2 2 2
IGridItemProvider d02541f1-fb81-4d64-ae32-f520f8a6dbd1
	get_Row 2 2 2
	get_Column 2 2 2
	get_RowSpan 2 2 2
	get_ColumnSpan 2 2 2
	get_ContainingGrid 2 2 2
ITableProvider 9c860395-97b3-490a-b52a-858cc22af166
	GetRowHeaders 2 2 2
	GetColumnHeaders 2 2 2
	get_RowOrColumnMajor 2 2 2
ITableItemProvider b9734fa6-771f-4d78-9c90-2517999349cd
	GetRowHeaderItems 2 2 2
	GetColumnHeaderItems 2 2 2
ITextChildProvider 4c2de2b9-c88f-4f88-a111-f1d336b7d1a9
	get_TextContainer 2 2 2
	get_TextRange 2 2 2
`

type goldenMethod struct {
	name  string
	words [nABI]int
	tramp [nABI]bool
}

type goldenIface struct {
	name, iid string
	methods   []goldenMethod
}

func parseGoldenVtables(t *testing.T) (unk goldenIface, ifs []goldenIface) {
	t.Helper()
	for _, line := range strings.Split(strings.TrimSpace(goldenVtables), "\n") {
		f := strings.Fields(line)
		if !strings.HasPrefix(line, "\t") {
			ifs = append(ifs, goldenIface{name: f[0], iid: f[1]})
			continue
		}
		g := goldenMethod{name: f[0]}
		for a := range nABI {
			s, star := strings.CutSuffix(f[1+a], "*")
			n, err := strconv.Atoi(s)
			if err != nil {
				t.Fatalf("golden line %q: %v", line, err)
			}
			g.words[a], g.tramp[a] = n, star
		}
		ifs[len(ifs)-1].methods = append(ifs[len(ifs)-1].methods, g)
	}
	return ifs[0], ifs[1:]
}

func (g guid) String() string {
	return fmt.Sprintf("%08x-%04x-%04x-%02x%02x-%x", g.d1, g.d2, g.d3, g.d4[0], g.d4[1], g.d4[2:])
}

// TestUIAVtableGolden: 12.1 items 1 and 13.
func TestUIAVtableGolden(t *testing.T) {
	unk, golden := parseGoldenVtables(t)
	if got := iidIUnknown.String(); got != unk.iid {
		t.Errorf("IID_IUnknown = %s, want %s", got, unk.iid)
	}
	if len(golden) != int(nIfaces) {
		t.Fatalf("method table has %d interfaces, golden %d", nIfaces, len(golden))
	}
	for k, g := range golden {
		ci := comIfaces[k]
		if ci.name != g.name {
			t.Errorf("interface %d is %s, want %s", k, ci.name, g.name)
			continue
		}
		if got := ci.iid.String(); got != g.iid {
			t.Errorf("%s IID = %s, want %s", g.name, got, g.iid)
		}
		want := append(append([]goldenMethod(nil), unk.methods...), g.methods...)
		if len(ci.methods) != len(want) {
			t.Errorf("%s has %d slots, want %d", g.name, len(ci.methods), len(want))
			continue
		}
		if len(ci.methods) > maxSlots {
			t.Errorf("%s has %d slots, more than maxSlots %d", g.name, len(ci.methods), maxSlots)
		}
		for s, w := range want {
			m := &ci.methods[s]
			if m.name != w.name {
				t.Errorf("%s slot %d is %s, want %s", g.name, s, m.name, w.name)
				continue
			}
			for a := range nABI {
				if got := wordsOf(m, a); got != w.words[a] {
					t.Errorf("%s::%s takes %d words on %s, want %d", g.name, m.name, got, abiNames[a], w.words[a])
				}
				if got := needsTrampoline(a, m.ps); got != w.tramp[a] {
					t.Errorf("%s::%s trampoline on %s = %v, want %v", g.name, m.name, abiNames[a], got, w.tramp[a])
				}
			}
		}
	}
	// Only the methods named in section 10.1 need a trampoline.
	n := 0
	for i := range nIfaces {
		for s := range comIfaces[i].methods {
			if needsTrampoline(abiAMD64, comIfaces[i].methods[s].ps) || needsTrampoline(abiARM64, comIfaces[i].methods[s].ps) {
				n++
			}
		}
	}
	if n != 4 {
		t.Errorf("%d slots need a trampoline somewhere, want 4", n)
	}
}

// goldenIDs is typed from the SDK headers (uiautomationcore.idl,
// uiautomationclient.idl, uiautomationcoreapi.h, winerror.h, wtypes.h).
const goldenIDs = `
S_OK 0x0
E_NOTIMPL 0x80004001
E_NOINTERFACE 0x80004002
E_FAIL 0x80004005
E_ACCESSDENIED 0x80070005
E_OUTOFMEMORY 0x8007000E
E_INVALIDARG 0x80070057
UIA_E_ELEMENTNOTENABLED 0x80040200
UIA_E_ELEMENTNOTAVAILABLE 0x80040201
UIA_E_NOTSUPPORTED 0x80040204
UIA_E_TIMEOUT 0x80131505
UIA_E_INVALIDOPERATION 0x80131509
UiaAppendRuntimeId 3
UiaRootObjectId -25
ProviderOptions_ServerSideProvider 0x2
ProviderOptions_UseComThreading 0x20
NavigateDirection_Parent 0
NavigateDirection_NextSibling 1
NavigateDirection_PreviousSibling 2
NavigateDirection_FirstChild 3
NavigateDirection_LastChild 4
UIA_InvokePatternId 10000
UIA_SelectionPatternId 10001
UIA_ValuePatternId 10002
UIA_RangeValuePatternId 10003
UIA_ScrollPatternId 10004
UIA_ExpandCollapsePatternId 10005
UIA_GridPatternId 10006
UIA_GridItemPatternId 10007
UIA_TablePatternId 10012
UIA_TableItemPatternId 10013
UIA_ScrollItemPatternId 10017
UIA_ScrollHorizontalScrollPercentPropertyId 30053
UIA_ScrollVerticalScrollPercentPropertyId 30055
UIA_ScrollHorizontallyScrollablePropertyId 30057
UIA_ScrollVerticallyScrollablePropertyId 30058
UIA_GridRowCountPropertyId 30062
UIA_GridColumnCountPropertyId 30063
ScrollAmount_LargeDecrement 0
ScrollAmount_SmallDecrement 1
ScrollAmount_NoAmount 2
ScrollAmount_LargeIncrement 3
ScrollAmount_SmallIncrement 4
RowOrColumnMajor_RowMajor 0
UIA_ScrollPatternNoScroll -1
UIA_SelectionItemPatternId 10010
UIA_TextPatternId 10014
UIA_TextChildPatternId 10029
UIA_TogglePatternId 10015
UIA_ToolTipOpenedEventId 20000
UIA_MenuOpenedEventId 20003
UIA_AutomationFocusChangedEventId 20005
UIA_MenuClosedEventId 20007
UIA_SelectionItem_ElementAddedToSelectionEventId 20010
UIA_SelectionItem_ElementRemovedFromSelectionEventId 20011
UIA_SelectionItem_ElementSelectedEventId 20012
UIA_Selection_InvalidatedEventId 20013
UIA_Text_TextSelectionChangedEventId 20014
UIA_Text_TextChangedEventId 20015
UIA_LiveRegionChangedEventId 20024
UIA_ControlTypePropertyId 30003
UIA_LocalizedControlTypePropertyId 30004
UIA_NamePropertyId 30005
UIA_HasKeyboardFocusPropertyId 30008
UIA_IsKeyboardFocusablePropertyId 30009
UIA_IsEnabledPropertyId 30010
UIA_AutomationIdPropertyId 30011
UIA_HelpTextPropertyId 30013
UIA_IsControlElementPropertyId 30016
UIA_IsContentElementPropertyId 30017
UIA_IsPasswordPropertyId 30019
UIA_IsOffscreenPropertyId 30022
UIA_OrientationPropertyId 30023
UIA_FrameworkIdPropertyId 30024
UIA_ValueValuePropertyId 30045
UIA_RangeValueValuePropertyId 30047
UIA_ExpandCollapseExpandCollapseStatePropertyId 30070
UIA_ToggleToggleStatePropertyId 30086
UIA_LiveSettingPropertyId 30135
UIA_LevelPropertyId 30154
UIA_HeadingLevelPropertyId 30173
UIA_IsDialogPropertyId 30174
UIA_ButtonControlTypeId 50000
UIA_CheckBoxControlTypeId 50002
UIA_ComboBoxControlTypeId 50003
UIA_EditControlTypeId 50004
UIA_HyperlinkControlTypeId 50005
UIA_ImageControlTypeId 50006
UIA_ListItemControlTypeId 50007
UIA_ListControlTypeId 50008
UIA_MenuControlTypeId 50009
UIA_MenuBarControlTypeId 50010
UIA_MenuItemControlTypeId 50011
UIA_ProgressBarControlTypeId 50012
UIA_RadioButtonControlTypeId 50013
UIA_SliderControlTypeId 50015
UIA_SpinnerControlTypeId 50016
UIA_StatusBarControlTypeId 50017
UIA_TabControlTypeId 50018
UIA_TabItemControlTypeId 50019
UIA_TextControlTypeId 50020
UIA_ToolBarControlTypeId 50021
UIA_ToolTipControlTypeId 50022
UIA_TreeControlTypeId 50023
UIA_TreeItemControlTypeId 50024
UIA_CustomControlTypeId 50025
UIA_GroupControlTypeId 50026
UIA_DataItemControlTypeId 50029
UIA_WindowControlTypeId 50032
UIA_PaneControlTypeId 50033
UIA_HeaderItemControlTypeId 50035
UIA_TableControlTypeId 50036
UIA_SeparatorControlTypeId 50038
HeadingLevel1 80051
ToggleState_Off 0
ToggleState_On 1
ToggleState_Indeterminate 2
ExpandCollapseState_Collapsed 0
ExpandCollapseState_Expanded 1
ExpandCollapseState_PartiallyExpanded 2
ExpandCollapseState_LeafNode 3
SupportedTextSelection_None 0
SupportedTextSelection_Single 1
SupportedTextSelection_Multiple 2
StructureChangeType_ChildAdded 0
StructureChangeType_ChildRemoved 1
StructureChangeType_ChildrenInvalidated 2
StructureChangeType_ChildrenBulkAdded 3
StructureChangeType_ChildrenBulkRemoved 4
StructureChangeType_ChildrenReordered 5
TextUnit_Character 0
TextUnit_Format 1
TextUnit_Word 2
TextUnit_Line 3
TextUnit_Paragraph 4
TextUnit_Page 5
TextUnit_Document 6
TextPatternRangeEndpoint_Start 0
TextPatternRangeEndpoint_End 1
LiveSetting_Off 0
LiveSetting_Polite 1
LiveSetting_Assertive 2
OrientationType_None 0
OrientationType_Horizontal 1
OrientationType_Vertical 2
NotificationKind_ActionCompleted 2
NotificationKind_Other 4
NotificationProcessing_ImportantMostRecent 1
NotificationProcessing_All 2
NotificationProcessing_MostRecent 3
UIA_AriaPropertiesPropertyId 30102
UIA_IsDataValidForFormPropertyId 30103
VT_EMPTY 0
VT_I4 3
VT_R8 5
VT_BSTR 8
VT_BOOL 11
VT_UNKNOWN 13
`

// ourIDs maps the SDK names to the package's constants.
var ourIDs = map[string]int64{
	"S_OK": int64(sOK), "E_NOTIMPL": int64(eNotImpl), "E_NOINTERFACE": int64(eNoInterface),
	"E_FAIL": int64(eFail), "E_ACCESSDENIED": int64(eAccessDenied), "E_OUTOFMEMORY": int64(eOutOfMemory),
	"E_INVALIDARG":              int64(eInvalidArg),
	"UIA_E_ELEMENTNOTENABLED":   int64(uiaEElementNotEnabled),
	"UIA_E_ELEMENTNOTAVAILABLE": int64(uiaEElementNotAvailable),
	"UIA_E_NOTSUPPORTED":        int64(uiaENotSupported),
	"UIA_E_TIMEOUT":             int64(uiaETimeout),
	"UIA_E_INVALIDOPERATION":    int64(uiaEInvalidOperation),

	"UiaAppendRuntimeId": uiaAppendRuntimeID, "UiaRootObjectId": uiaRootObjectID,
	"ProviderOptions_ServerSideProvider": providerOptionsServerSide,
	"ProviderOptions_UseComThreading":    providerOptionsUseComThreading,
	"NavigateDirection_Parent":           navParent, "NavigateDirection_NextSibling": navNextSibling,
	"NavigateDirection_PreviousSibling": navPreviousSibling, "NavigateDirection_FirstChild": navFirstChild,
	"NavigateDirection_LastChild": navLastChild,

	"UIA_InvokePatternId": uiaInvokePatternID, "UIA_SelectionPatternId": uiaSelectionPatternID,
	"UIA_ValuePatternId": uiaValuePatternID, "UIA_RangeValuePatternId": uiaRangeValuePatternID,
	"UIA_ScrollPatternId": uiaScrollPatternID, "UIA_ExpandCollapsePatternId": uiaExpandCollapsePatternID,
	"UIA_SelectionItemPatternId": uiaSelectionItemPatternID, "UIA_TextPatternId": uiaTextPatternID,
	"UIA_TogglePatternId": uiaTogglePatternID, "UIA_TextChildPatternId": uiaTextChildPatternID,
	"UIA_GridPatternId": uiaGridPatternID, "UIA_GridItemPatternId": uiaGridItemPatternID,
	"UIA_TablePatternId": uiaTablePatternID, "UIA_TableItemPatternId": uiaTableItemPatternID,
	"UIA_ScrollItemPatternId":                     uiaScrollItemPatternID,
	"UIA_ScrollHorizontalScrollPercentPropertyId": uiaScrollHorizontalScrollPercentPropertyID,
	"UIA_ScrollVerticalScrollPercentPropertyId":   uiaScrollVerticalScrollPercentPropertyID,
	"UIA_ScrollHorizontallyScrollablePropertyId":  uiaScrollHorizontallyScrollablePropertyID,
	"UIA_ScrollVerticallyScrollablePropertyId":    uiaScrollVerticallyScrollablePropertyID,
	"UIA_GridRowCountPropertyId":                  uiaGridRowCountPropertyID,
	"UIA_GridColumnCountPropertyId":               uiaGridColumnCountPropertyID,
	"ScrollAmount_LargeDecrement":                 scrollAmountLargeDecrement,
	"ScrollAmount_SmallDecrement":                 scrollAmountSmallDecrement,
	"ScrollAmount_NoAmount":                       scrollAmountNoAmount,
	"ScrollAmount_LargeIncrement":                 scrollAmountLargeIncrement,
	"ScrollAmount_SmallIncrement":                 scrollAmountSmallIncrement,
	"RowOrColumnMajor_RowMajor":                   rowOrColumnMajorRow,
	"UIA_ScrollPatternNoScroll":                   uiaScrollPatternNoScroll,

	"UIA_ToolTipOpenedEventId": uiaToolTipOpenedEventID, "UIA_MenuOpenedEventId": uiaMenuOpenedEventID,
	"UIA_AutomationFocusChangedEventId":                    uiaAutomationFocusChangedEventID,
	"UIA_MenuClosedEventId":                                uiaMenuClosedEventID,
	"UIA_SelectionItem_ElementAddedToSelectionEventId":     uiaSelectionItemElementAddedToSelectionEventID,
	"UIA_SelectionItem_ElementRemovedFromSelectionEventId": uiaSelectionItemElementRemovedFromSelectionEventID,
	"UIA_SelectionItem_ElementSelectedEventId":             uiaSelectionItemElementSelectedEventID,
	"UIA_Selection_InvalidatedEventId":                     uiaSelectionInvalidatedEventID,
	"UIA_Text_TextSelectionChangedEventId":                 uiaTextTextSelectionChangedEventID,
	"UIA_Text_TextChangedEventId":                          uiaTextTextChangedEventID,
	"UIA_LiveRegionChangedEventId":                         uiaLiveRegionChangedEventID,

	"UIA_ControlTypePropertyId": uiaControlTypePropertyID, "UIA_LocalizedControlTypePropertyId": uiaLocalizedControlTypePropertyID,
	"UIA_NamePropertyId": uiaNamePropertyID, "UIA_HasKeyboardFocusPropertyId": uiaHasKeyboardFocusPropertyID,
	"UIA_IsKeyboardFocusablePropertyId": uiaIsKeyboardFocusablePropertyID, "UIA_IsEnabledPropertyId": uiaIsEnabledPropertyID,
	"UIA_AutomationIdPropertyId": uiaAutomationIDPropertyID, "UIA_HelpTextPropertyId": uiaHelpTextPropertyID,
	"UIA_IsControlElementPropertyId": uiaIsControlElementPropertyID, "UIA_IsContentElementPropertyId": uiaIsContentElementPropertyID,
	"UIA_IsPasswordPropertyId": uiaIsPasswordPropertyID, "UIA_IsOffscreenPropertyId": uiaIsOffscreenPropertyID,
	"UIA_OrientationPropertyId": uiaOrientationPropertyID, "UIA_FrameworkIdPropertyId": uiaFrameworkIDPropertyID,
	"UIA_ValueValuePropertyId": uiaValueValuePropertyID, "UIA_RangeValueValuePropertyId": uiaRangeValueValuePropertyID,
	"UIA_ExpandCollapseExpandCollapseStatePropertyId": uiaExpandCollapseExpandCollapseStatePropertyID,
	"UIA_ToggleToggleStatePropertyId":                 uiaToggleToggleStatePropertyID,
	"UIA_LiveSettingPropertyId":                       uiaLiveSettingPropertyID, "UIA_LevelPropertyId": uiaLevelPropertyID,
	"UIA_HeadingLevelPropertyId": uiaHeadingLevelPropertyID, "UIA_IsDialogPropertyId": uiaIsDialogPropertyID,

	"UIA_ButtonControlTypeId": uiaButtonControlTypeID, "UIA_CheckBoxControlTypeId": uiaCheckBoxControlTypeID,
	"UIA_ComboBoxControlTypeId": uiaComboBoxControlTypeID, "UIA_EditControlTypeId": uiaEditControlTypeID,
	"UIA_HyperlinkControlTypeId": uiaHyperlinkControlTypeID, "UIA_ImageControlTypeId": uiaImageControlTypeID,
	"UIA_ListItemControlTypeId": uiaListItemControlTypeID, "UIA_ListControlTypeId": uiaListControlTypeID,
	"UIA_MenuControlTypeId": uiaMenuControlTypeID, "UIA_MenuBarControlTypeId": uiaMenuBarControlTypeID,
	"UIA_MenuItemControlTypeId": uiaMenuItemControlTypeID, "UIA_ProgressBarControlTypeId": uiaProgressBarControlTypeID,
	"UIA_RadioButtonControlTypeId": uiaRadioButtonControlTypeID, "UIA_SliderControlTypeId": uiaSliderControlTypeID,
	"UIA_SpinnerControlTypeId": uiaSpinnerControlTypeID, "UIA_StatusBarControlTypeId": uiaStatusBarControlTypeID,
	"UIA_TabControlTypeId": uiaTabControlTypeID, "UIA_TabItemControlTypeId": uiaTabItemControlTypeID,
	"UIA_TextControlTypeId": uiaTextControlTypeID, "UIA_ToolBarControlTypeId": uiaToolBarControlTypeID,
	"UIA_ToolTipControlTypeId": uiaToolTipControlTypeID, "UIA_TreeControlTypeId": uiaTreeControlTypeID,
	"UIA_TreeItemControlTypeId": uiaTreeItemControlTypeID, "UIA_CustomControlTypeId": uiaCustomControlTypeID,
	"UIA_GroupControlTypeId": uiaGroupControlTypeID, "UIA_DataItemControlTypeId": uiaDataItemControlTypeID,
	"UIA_WindowControlTypeId": uiaWindowControlTypeID, "UIA_PaneControlTypeId": uiaPaneControlTypeID,
	"UIA_HeaderItemControlTypeId": uiaHeaderItemControlTypeID, "UIA_TableControlTypeId": uiaTableControlTypeID,
	"UIA_SeparatorControlTypeId": uiaSeparatorControlTypeID,
	"HeadingLevel1":              uiaHeadingLevel1,

	"ToggleState_Off": toggleStateOff, "ToggleState_On": toggleStateOn, "ToggleState_Indeterminate": toggleStateIndeterminate,
	"ExpandCollapseState_Collapsed": expandCollapseStateCollapsed, "ExpandCollapseState_Expanded": expandCollapseStateExpanded,
	"ExpandCollapseState_PartiallyExpanded": expandCollapseStatePartiallyExpanded,
	"ExpandCollapseState_LeafNode":          expandCollapseStateLeafNode,
	"SupportedTextSelection_None":           supportedTextSelectionNone, "SupportedTextSelection_Single": supportedTextSelectionSingle,
	"SupportedTextSelection_Multiple": supportedTextSelectionMultiple,
	"StructureChangeType_ChildAdded":  structureChangeChildAdded, "StructureChangeType_ChildRemoved": structureChangeChildRemoved,
	"StructureChangeType_ChildrenInvalidated": structureChangeChildrenInvalidated,
	"StructureChangeType_ChildrenBulkAdded":   structureChangeChildrenBulkAdded,
	"StructureChangeType_ChildrenBulkRemoved": structureChangeChildrenBulkRemoved,
	"StructureChangeType_ChildrenReordered":   structureChangeChildrenReordered,
	"TextUnit_Character":                      textUnitCharacter, "TextUnit_Format": textUnitFormat, "TextUnit_Word": textUnitWord,
	"TextUnit_Line": textUnitLine, "TextUnit_Paragraph": textUnitParagraph, "TextUnit_Page": textUnitPage,
	"TextUnit_Document":              textUnitDocument,
	"TextPatternRangeEndpoint_Start": textEndpointStart, "TextPatternRangeEndpoint_End": textEndpointEnd,
	"LiveSetting_Off": liveSettingOff, "LiveSetting_Polite": liveSettingPolite, "LiveSetting_Assertive": liveSettingAssertive,
	"OrientationType_None": orientationNone, "OrientationType_Horizontal": orientationHorizontal,
	"OrientationType_Vertical": orientationVertical,
	"NotificationKind_Other":   notificationKindOther, "NotificationProcessing_All": notificationProcessingAll,
	"NotificationKind_ActionCompleted":           notificationKindActionCompleted,
	"NotificationProcessing_ImportantMostRecent": notificationProcessingImportantMostRecent,
	"NotificationProcessing_MostRecent":          notificationProcessingMostRecent,
	"UIA_AriaPropertiesPropertyId":               uiaAriaPropertiesPropertyID,
	"UIA_IsDataValidForFormPropertyId":           uiaIsDataValidForFormPropertyID,
	"VT_EMPTY":                                   vtEmpty, "VT_I4": vtI4, "VT_R8": vtR8, "VT_BSTR": vtBSTR, "VT_BOOL": vtBool, "VT_UNKNOWN": vtUnknown,
}

func TestUIAIdentifiersGolden(t *testing.T) {
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(goldenIDs), "\n") {
		f := strings.Fields(line)
		want, err := strconv.ParseInt(f[1], 0, 64)
		if err != nil {
			t.Fatalf("golden line %q: %v", line, err)
		}
		got, ok := ourIDs[f[0]]
		if !ok {
			t.Errorf("%s has no constant", f[0])
			continue
		}
		seen[f[0]] = true
		if got != want {
			t.Errorf("%s = %#x, want %#x", f[0], got, want)
		}
	}
	for name := range ourIDs {
		if !seen[name] {
			t.Errorf("%s is not in the golden table", name)
		}
	}
}

// TestUIALayout: 12.1 item 3 and section 10.3. Run under GOARCH=386 and
// amd64.
func TestUIALayout(t *testing.T) {
	is64 := ptrSize == 8
	pick := func(a, b uintptr) uintptr {
		if is64 {
			return b
		}
		return a
	}
	var v variant
	var sa safeArray
	for _, c := range []struct {
		what      string
		got, want uintptr
	}{
		{"sizeof VARIANT", unsafe.Sizeof(v), pick(16, 24)},
		{"VARIANT.vt", unsafe.Offsetof(v.vt), 0},
		{"VARIANT.val", unsafe.Offsetof(v.data), 8},
		{"sizeof UiaRect", unsafe.Sizeof(uiaRect{}), 32},
		{"sizeof UiaPoint", unsafe.Sizeof(uiaPoint{}), 16},
		{"sizeof GUID", unsafe.Sizeof(guid{}), 16},
		{"GUID.Data4", unsafe.Offsetof(guid{}.d4), 8},
		{"sizeof SAFEARRAY", unsafe.Sizeof(sa), pick(24, 32)},
		{"SAFEARRAY.cbElements", unsafe.Offsetof(sa.elemSize), 4},
		{"SAFEARRAY.pvData", unsafe.Offsetof(sa.data), pick(12, 16)},
		{"SAFEARRAY.rgsabound", unsafe.Offsetof(sa.count), pick(16, 24)},
		{"object block", blockSize, uintptr(nIfaces) * pick(4, 8)},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.what, c.got, c.want)
		}
	}
}

// TestUIAArgForms decodes each architecture's argument forms (section
// 10.1), the 386 stack words in particular, on any host.
func TestUIAArgForms(t *testing.T) {
	x, y := 12.375, -0.0625
	xb, yb := math.Float64bits(x), math.Float64bits(y)
	lo := func(b uint64) uintptr { return uintptr(uint32(b)) }
	hi := func(b uint64) uintptr { return uintptr(uint32(b >> 32)) }
	fromPoint := comIfaces[uiFragmentRoot].methods[3].ps // x, y, out
	rangeFromPoint := comIfaces[uiText].methods[6].ps    // point, out
	findAttribute := comIfaces[uiTextRange].methods[7].ps

	c := callArgs{abi386, fromPoint, []uintptr{lo(xb), hi(xb), lo(yb), hi(yb), 0xA0}}
	if c.f64(0) != x || c.f64(1) != y || c.out(2) != 0xA0 {
		t.Errorf("386 ElementProviderFromPoint: %v %v %#x", c.f64(0), c.f64(1), c.out(2))
	}
	if ptrSize == 8 {
		for _, a := range []abi{abiAMD64, abiARM64} {
			c = callArgs{a, fromPoint, []uintptr{uintptr(xb), uintptr(yb), 0xA0}}
			if c.f64(0) != x || c.f64(1) != y || c.out(2) != 0xA0 {
				t.Errorf("%s ElementProviderFromPoint: %v %v %#x", abiNames[a], c.f64(0), c.f64(1), c.out(2))
			}
		}
		c = callArgs{abiARM64, rangeFromPoint, []uintptr{uintptr(xb), uintptr(yb), 0xB0}}
		if p, ok := c.point(0); !ok || p != (uiaPoint{x, y}) || c.out(1) != 0xB0 {
			t.Errorf("arm64 RangeFromPoint: %v %v %#x", p, ok, c.out(1))
		}
	}
	c = callArgs{abi386, rangeFromPoint, []uintptr{lo(xb), hi(xb), lo(yb), hi(yb), 0xB0}}
	if p, ok := c.point(0); !ok || p != (uiaPoint{x, y}) || c.out(1) != 0xB0 {
		t.Errorf("386 RangeFromPoint: %v %v %#x", p, ok, c.out(1))
	}
	pt := (*uiaPoint)(ptrAt(testMem.alloc(16)))
	*pt = uiaPoint{x, y}
	c = callArgs{abiAMD64, rangeFromPoint, []uintptr{uintptr(unsafe.Pointer(pt)), 0xB0}}
	if p, ok := c.point(0); !ok || p != (uiaPoint{x, y}) || c.out(1) != 0xB0 {
		t.Errorf("amd64 RangeFromPoint: %v %v %#x", p, ok, c.out(1))
	}
	c = callArgs{abiAMD64, rangeFromPoint, []uintptr{0, 0xB0}}
	if _, ok := c.point(0); ok {
		t.Error("amd64 RangeFromPoint accepted a NULL point")
	}

	// FindAttribute(id, VARIANT, backward, out): a VT_I4 of -7.
	c = callArgs{abi386, findAttribute, []uintptr{40001, vtI4, 0, uintptr(uint32(0xFFFFFFF9)), 0, 1, 0xC0}}
	if v, ok := c.variantIn(1); !ok || v.vt != vtI4 || v.i4() != -7 || c.word(2) != 1 || c.out(3) != 0xC0 || c.word(0) != 40001 {
		t.Errorf("386 FindAttribute: %+v %v backward %d out %#x", v, ok, c.word(2), c.out(3))
	}
	vp := (*variant)(ptrAt(testMem.alloc(unsafe.Sizeof(variant{}))))
	vp.setI4(-7)
	c = callArgs{hostABI, findAttribute, []uintptr{40001, uintptr(unsafe.Pointer(vp)), 1, 0xC0}}
	if hostABI != abi386 {
		if v, ok := c.variantIn(1); !ok || v.i4() != -7 || c.word(2) != 1 || c.out(3) != 0xC0 {
			t.Errorf("%s FindAttribute: %+v %v", abiNames[hostABI], v, ok)
		}
	}
}

func FuzzUIAWords386(f *testing.F) {
	f.Add(uint64(0), uint64(math.Float64bits(1.5)))
	f.Add(uint64(math.Float64bits(math.Inf(-1))), uint64(math.Float64bits(math.NaN())))
	f.Fuzz(func(t *testing.T, xb, yb uint64) {
		w := []uintptr{uintptr(uint32(xb)), uintptr(uint32(xb >> 32)), uintptr(uint32(yb)), uintptr(uint32(yb >> 32)), 0}
		c := callArgs{abi386, comIfaces[uiFragmentRoot].methods[3].ps, w}
		if math.Float64bits(c.f64(0)) != xb || math.Float64bits(c.f64(1)) != yb {
			t.Fatalf("f64 words %x %x decode to %x %x", xb, yb, math.Float64bits(c.f64(0)), math.Float64bits(c.f64(1)))
		}
		c = callArgs{abi386, comIfaces[uiText].methods[6].ps, w}
		p, _ := c.point(0)
		if math.Float64bits(p.x) != xb || math.Float64bits(p.y) != yb {
			t.Fatalf("point words %x %x decode to %v", xb, yb, p)
		}
	})
}

// TestUIARolePatterns: every Role has a row in the fixed interface table,
// so a new role cannot be forgotten (12.1 item 4, for the part slice 2
// owns).
func TestUIARolePatterns(t *testing.T) {
	// The roles are counted from the source of a11y.go, not from a
	// constant named here, so a role added after the last one known
	// today fails the test too (#51 review 5920, nit 3).
	n := countRoles(t)
	if len(rolePatterns) != n {
		t.Errorf("rolePatterns has %d rows, a11y.go declares %d roles", len(rolePatterns), n)
	}
	if s := ifacesOf(Role(n), false); s != setOf(uiSimple, uiFragment) {
		t.Errorf("unknown role serves %b, want Simple and Fragment only", s)
	}
	if ifacesOf(RoleTerminal, false) != ifacesOf(RoleTextArea, false) {
		t.Errorf("terminal serves %b, want the text area's %b", ifacesOf(RoleTerminal, false), ifacesOf(RoleTextArea, false))
	}
	if s := ifacesOf(RolePassword, false); s.has(uiText) || !s.has(uiValue) {
		t.Errorf("password serves %b: want Value and never Text", s)
	}
	if !ifacesOf(RoleWindow, true).has(uiFragmentRoot) || ifacesOf(RoleWindow, false).has(uiFragmentRoot) {
		t.Error("FragmentRoot must be served by a root only")
	}
	for r, s := range rolePatterns {
		if s&setOf(uiSimple, uiFragment, uiFragmentRoot, uiTextRange) != 0 {
			t.Errorf("role %d lists a non-pattern interface", r)
		}
	}
}

// countRoles counts the constants of type Role declared in a11y.go: the
// const block whose first constant has type Role, iota-numbered.
func countRoles(t *testing.T) int {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "a11y.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST || len(g.Specs) == 0 {
			continue
		}
		first := g.Specs[0].(*ast.ValueSpec)
		if id, ok := first.Type.(*ast.Ident); !ok || id.Name != "Role" {
			continue
		}
		n := 0
		for _, sp := range g.Specs {
			vs := sp.(*ast.ValueSpec)
			if vs.Type != nil && vs.Type.(*ast.Ident).Name != "Role" || len(vs.Values) > 0 && sp != first {
				t.Fatalf("the Role block of a11y.go has a constant this count does not understand: %s", vs.Names[0].Name)
			}
			n += len(vs.Names)
		}
		return n
	}
	t.Fatal("no Role const block in a11y.go")
	return 0
}

// FuzzUIAVariantIn: a VARIANT passed by value comes from the client. On
// 386 its four stack words decode to exactly those 16 bytes; on 64-bit
// the pointer form copies the caller's 24 bytes; a NULL pointer is
// refused (#51 review 5920, nit 5).
func FuzzUIAVariantIn(f *testing.F) {
	f.Add(uint32(vtI4), uint32(0), uint32(0xFFFFFFF9), uint32(0), false)
	f.Add(uint32(vtBSTR), uint32(0xdeadbeef), uint32(0x1000), uint32(0x2000), true)
	ps := comIfaces[uiTextRange].methods[7].ps // FindAttribute(id, VARIANT, backward, out)
	f.Fuzz(func(t *testing.T, w0, w1, w2, w3 uint32, null bool) {
		c := callArgs{abi386, ps, []uintptr{7, uintptr(w0), uintptr(w1), uintptr(w2), uintptr(w3), 1, 0xC0}}
		v, ok := c.variantIn(1)
		raw := *(*[4]uint32)(unsafe.Pointer(&v))
		if !ok || raw != [4]uint32{w0, w1, w2, w3} || c.word(2) != 1 || c.out(3) != 0xC0 {
			t.Fatalf("386 VARIANT words %x decode to %x %v", []uint32{w0, w1, w2, w3}, raw, ok)
		}
		if ptrSize != 8 {
			return
		}
		src := (*variant)(ptrAt(testMem.alloc(unsafe.Sizeof(variant{}))))
		*(*[6]uint32)(unsafe.Pointer(src)) = [6]uint32{w0, w1, w2, w3, w0 ^ w3, w1 ^ w2}
		p := uintptr(unsafe.Pointer(src))
		if null {
			p = 0
		}
		c = callArgs{abiAMD64, ps, []uintptr{7, p, 1, 0xC0}}
		v, ok = c.variantIn(1)
		if null != !ok || ok && v != *src {
			t.Fatalf("64-bit VARIANT at %#x: %+v %v, want %+v", p, v, ok, *src)
		}
	})
}

// FuzzUIABSTR: a BSTR's length prefix is trusted and capped; whatever
// the units, a round trip through the provider's decoder gives back the
// string they encode, and a length over the cap is refused.
func FuzzUIABSTR(f *testing.F) {
	f.Add([]byte("h\x00i\x00"), 4)
	f.Add([]byte{0x3d, 0xd8, 0x00, 0xde}, 1) // a surrogate pair, cap below it
	f.Add([]byte{0x00, 0xd8}, 9)             // a lone surrogate
	f.Fuzz(func(t *testing.T, b []byte, limit int) {
		if limit < 0 || limit > 1<<16 || len(b) > 1<<16 {
			return
		}
		units := make([]uint16, len(b)/2)
		for k := range units {
			units[k] = uint16(b[2*k]) | uint16(b[2*k+1])<<8
		}
		m := testMem.alloc(4 + uintptr(len(units))*2 + 2)
		*(*uint32)(ptrAt(m)) = uint32(len(units) * 2)
		copy(unsafe.Slice((*uint16)(ptrAt(m+4)), len(units)), units)
		s, ok := bstrString(m+4, limit)
		if len(units) > limit {
			if ok {
				t.Fatalf("%d units passed a cap of %d", len(units), limit)
			}
			return
		}
		if !ok || s != string(utf16.Decode(units)) {
			t.Fatalf("BSTR %x decodes to %q %v", units, s, ok)
		}
	})
}

// FuzzUIAWSTR: an LPCWSTR is read up to its terminator, never past the
// cap, and refused when no terminator comes within the cap.
func FuzzUIAWSTR(f *testing.F) {
	f.Add([]byte("a\x00b\x00\x00\x00"), 8)
	f.Add([]byte{0x41, 0x00}, 0)
	f.Fuzz(func(t *testing.T, b []byte, limit int) {
		if limit < 0 || limit > 1<<16 || len(b) > 1<<16 {
			return
		}
		units := make([]uint16, len(b)/2)
		for k := range units {
			units[k] = uint16(b[2*k]) | uint16(b[2*k+1])<<8
		}
		// Memory after the units is a terminator only past the cap, so a
		// read beyond limit+1 units would find it and pass wrongly.
		m := testMem.alloc(uintptr(len(units)+limit+2) * 2)
		buf := unsafe.Slice((*uint16)(ptrAt(m)), len(units)+limit+2)
		for k := range buf {
			buf[k] = 'x'
		}
		copy(buf, units)
		buf[len(buf)-1] = 0
		s, ok := wstrString(m, limit)
		end := slices.Index(buf, 0)
		if end > limit {
			if ok {
				t.Fatalf("string of %d units passed a cap of %d", end, limit)
			}
			return
		}
		if !ok || s != string(utf16.Decode(buf[:end])) {
			t.Fatalf("LPCWSTR %x decodes to %q %v", buf[:end], s, ok)
		}
	})
}
