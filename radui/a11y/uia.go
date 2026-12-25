package a11y

// Identifiers and data layouts of Microsoft UI Automation (UIA), for the
// Windows adapter designed in UIA_DESIGN.md (issue #51). This file has no
// build tag so that the tables and layouts are tested on every platform.
//
// Every value here is pinned by uia_test.go against a golden table typed
// separately from the published uiautomationcore and uiautomationclient
// definitions and uiautomationcoreapi.h (UIA_DESIGN.md section 15 names
// the copies read; facts only, no code taken), winerror.h for the
// HRESULTs and wtypes.h for the VARIANT types.

// hresult is a COM result code. Only its low 32 bits are meaningful: on
// 64-bit Windows the upper half of the return register is undefined.
type hresult uint32

// COM and UIA result codes (winerror.h, uiautomationcoreapi.h).
const (
	sOK                     hresult = 0
	eNotImpl                hresult = 0x80004001
	eNoInterface            hresult = 0x80004002
	eFail                   hresult = 0x80004005
	eAccessDenied           hresult = 0x80070005
	eOutOfMemory            hresult = 0x8007000E
	eInvalidArg             hresult = 0x80070057
	uiaEElementNotEnabled   hresult = 0x80040200
	uiaEElementNotAvailable hresult = 0x80040201
	uiaENotSupported        hresult = 0x80040204
	uiaETimeout             hresult = 0x80131505
	uiaEInvalidOperation    hresult = 0x80131509
)

// Special values of uiautomationcoreapi.h.
const (
	uiaAppendRuntimeID = 3   // first element of a fragment's runtime ID
	uiaRootObjectID    = -25 // WM_GETOBJECT's lParam, compared as int32
)

// ProviderOptions values.
const (
	providerOptionsServerSide      = 0x2
	providerOptionsUseComThreading = 0x20
)

// NavigateDirection values.
const (
	navParent          = 0
	navNextSibling     = 1
	navPreviousSibling = 2
	navFirstChild      = 3
	navLastChild       = 4
)

// Control pattern IDs (UIA_...PatternId).
const (
	uiaInvokePatternID         = 10000
	uiaSelectionPatternID      = 10001
	uiaValuePatternID          = 10002
	uiaRangeValuePatternID     = 10003
	uiaScrollPatternID         = 10004
	uiaExpandCollapsePatternID = 10005
	uiaGridPatternID           = 10006
	uiaGridItemPatternID       = 10007
	uiaTablePatternID          = 10012
	uiaTableItemPatternID      = 10013
	uiaScrollItemPatternID     = 10017
	uiaSelectionItemPatternID  = 10010
	uiaTextPatternID           = 10014
	uiaTogglePatternID         = 10015
)

// Event IDs (UIA_...EventId).
const (
	uiaToolTipOpenedEventID                            = 20000
	uiaMenuOpenedEventID                               = 20003
	uiaAutomationFocusChangedEventID                   = 20005
	uiaMenuClosedEventID                               = 20007
	uiaSelectionItemElementAddedToSelectionEventID     = 20010
	uiaSelectionItemElementRemovedFromSelectionEventID = 20011
	uiaSelectionItemElementSelectedEventID             = 20012
	uiaSelectionInvalidatedEventID                     = 20013
	uiaTextTextSelectionChangedEventID                 = 20014
	uiaTextTextChangedEventID                          = 20015
	uiaLiveRegionChangedEventID                        = 20024
)

// Property IDs (UIA_...PropertyId).
const (
	uiaControlTypePropertyID                       = 30003
	uiaLocalizedControlTypePropertyID              = 30004
	uiaNamePropertyID                              = 30005
	uiaHasKeyboardFocusPropertyID                  = 30008
	uiaIsKeyboardFocusablePropertyID               = 30009
	uiaIsEnabledPropertyID                         = 30010
	uiaAutomationIDPropertyID                      = 30011
	uiaHelpTextPropertyID                          = 30013
	uiaIsControlElementPropertyID                  = 30016
	uiaIsContentElementPropertyID                  = 30017
	uiaIsPasswordPropertyID                        = 30019
	uiaIsOffscreenPropertyID                       = 30022
	uiaOrientationPropertyID                       = 30023
	uiaFrameworkIDPropertyID                       = 30024
	uiaValueValuePropertyID                        = 30045
	uiaScrollHorizontalScrollPercentPropertyID     = 30053
	uiaScrollVerticalScrollPercentPropertyID       = 30055
	uiaScrollHorizontallyScrollablePropertyID      = 30057
	uiaScrollVerticallyScrollablePropertyID        = 30058
	uiaGridRowCountPropertyID                      = 30062
	uiaGridColumnCountPropertyID                   = 30063
	uiaRangeValueValuePropertyID                   = 30047
	uiaExpandCollapseExpandCollapseStatePropertyID = 30070
	uiaToggleToggleStatePropertyID                 = 30086
	uiaLiveSettingPropertyID                       = 30135
	uiaPositionInSetPropertyID                     = 30152
	uiaSizeOfSetPropertyID                         = 30153
	uiaLevelPropertyID                             = 30154
	uiaHeadingLevelPropertyID                      = 30173
	uiaIsDialogPropertyID                          = 30174
	uiaAriaPropertiesPropertyID                    = 30102
	uiaIsDataValidForFormPropertyID                = 30103
)

// Control type IDs (UIA_...ControlTypeId).
const (
	uiaButtonControlTypeID      = 50000
	uiaCheckBoxControlTypeID    = 50002
	uiaComboBoxControlTypeID    = 50003
	uiaEditControlTypeID        = 50004
	uiaHyperlinkControlTypeID   = 50005
	uiaImageControlTypeID       = 50006
	uiaListItemControlTypeID    = 50007
	uiaListControlTypeID        = 50008
	uiaMenuControlTypeID        = 50009
	uiaMenuBarControlTypeID     = 50010
	uiaMenuItemControlTypeID    = 50011
	uiaProgressBarControlTypeID = 50012
	uiaRadioButtonControlTypeID = 50013
	uiaSliderControlTypeID      = 50015
	uiaSpinnerControlTypeID     = 50016
	uiaStatusBarControlTypeID   = 50017
	uiaTabControlTypeID         = 50018
	uiaTabItemControlTypeID     = 50019
	uiaTextControlTypeID        = 50020
	uiaToolBarControlTypeID     = 50021
	uiaToolTipControlTypeID     = 50022
	uiaTreeControlTypeID        = 50023
	uiaTreeItemControlTypeID    = 50024
	uiaCustomControlTypeID      = 50025
	uiaGroupControlTypeID       = 50026
	uiaDataItemControlTypeID    = 50029
	uiaWindowControlTypeID      = 50032
	uiaPaneControlTypeID        = 50033
	uiaHeaderItemControlTypeID  = 50035
	uiaTableControlTypeID       = 50036
	uiaSeparatorControlTypeID   = 50038
)

// HeadingLevel1; the other levels follow it.
const uiaHeadingLevel1 = 80051

// Enumerations of uiautomationcore.
const (
	toggleStateOff           = 0
	toggleStateOn            = 1
	toggleStateIndeterminate = 2

	expandCollapseStateCollapsed         = 0
	expandCollapseStateExpanded          = 1
	expandCollapseStatePartiallyExpanded = 2
	expandCollapseStateLeafNode          = 3

	supportedTextSelectionNone     = 0
	supportedTextSelectionSingle   = 1
	supportedTextSelectionMultiple = 2

	structureChangeChildAdded          = 0
	structureChangeChildRemoved        = 1
	structureChangeChildrenInvalidated = 2
	structureChangeChildrenBulkAdded   = 3
	structureChangeChildrenBulkRemoved = 4
	structureChangeChildrenReordered   = 5

	textUnitCharacter = 0
	textUnitFormat    = 1
	textUnitWord      = 2
	textUnitLine      = 3
	textUnitParagraph = 4
	textUnitPage      = 5
	textUnitDocument  = 6

	textEndpointStart = 0
	textEndpointEnd   = 1

	liveSettingOff       = 0
	liveSettingPolite    = 1
	liveSettingAssertive = 2

	orientationNone       = 0
	orientationHorizontal = 1
	orientationVertical   = 2

	notificationKindActionCompleted           = 2
	notificationKindOther                     = 4
	notificationProcessingImportantMostRecent = 1
	notificationProcessingAll                 = 2
	notificationProcessingMostRecent          = 3
)

// ScrollAmount and RowOrColumnMajor, and the percent of an axis that
// does not scroll.
const (
	scrollAmountLargeDecrement = 0
	scrollAmountSmallDecrement = 1
	scrollAmountNoAmount       = 2
	scrollAmountLargeIncrement = 3
	scrollAmountSmallIncrement = 4

	rowOrColumnMajorRow = 0

	uiaScrollPatternNoScroll = -1
)

// VARIANT types (wtypes.h).
const (
	vtEmpty   = 0
	vtI4      = 3
	vtR8      = 5
	vtBSTR    = 8
	vtBool    = 11
	vtUnknown = 13
	vtArray   = 0x2000 // with the element type
)

// guid is a COM GUID as laid out in memory: 16 bytes, the first three
// fields little-endian on every Windows architecture.
type guid struct {
	d1 uint32
	d2 uint16
	d3 uint16
	d4 [8]byte
}

// Interface IDs.
var (
	iidIUnknown                        = guid{0x00000000, 0x0000, 0x0000, [8]byte{0xc0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIRawElementProviderSimple       = guid{0xd6dd68d1, 0x86fd, 0x4332, [8]byte{0x86, 0x66, 0x9a, 0xbe, 0xde, 0xa2, 0xd2, 0x4c}}
	iidIRawElementProviderFragment     = guid{0xf7063da8, 0x8359, 0x439c, [8]byte{0x92, 0x97, 0xbb, 0xc5, 0x29, 0x9a, 0x7d, 0x87}}
	iidIRawElementProviderFragmentRoot = guid{0x620ce2a5, 0xab8f, 0x40a9, [8]byte{0x86, 0xcb, 0xde, 0x3c, 0x75, 0x59, 0x9b, 0x58}}
	iidIInvokeProvider                 = guid{0x54fcb24b, 0xe18e, 0x47a2, [8]byte{0xb4, 0xd3, 0xec, 0xcb, 0xe7, 0x75, 0x99, 0xa2}}
	iidIToggleProvider                 = guid{0x56d00bd0, 0xc4f4, 0x433c, [8]byte{0xa8, 0x36, 0x1a, 0x52, 0xa5, 0x7e, 0x08, 0x92}}
	iidIValueProvider                  = guid{0xc7935180, 0x6fb3, 0x4201, [8]byte{0xb1, 0x74, 0x7d, 0xf7, 0x3a, 0xdb, 0xf6, 0x4a}}
	iidIRangeValueProvider             = guid{0x36dc7aef, 0x33e6, 0x4691, [8]byte{0xaf, 0xe1, 0x2b, 0xe7, 0x27, 0x4b, 0x3d, 0x33}}
	iidIExpandCollapseProvider         = guid{0xd847d3a5, 0xcab0, 0x4a98, [8]byte{0x8c, 0x32, 0xec, 0xb4, 0x5c, 0x59, 0xad, 0x24}}
	iidISelectionItemProvider          = guid{0x2acad808, 0xb2d4, 0x452d, [8]byte{0xa4, 0x07, 0x91, 0xff, 0x1a, 0xd1, 0x67, 0xb2}}
	iidISelectionProvider              = guid{0xfb8b03af, 0x3bdf, 0x48d4, [8]byte{0xbd, 0x36, 0x1a, 0x65, 0x79, 0x3b, 0xe1, 0x68}}
	iidITextProvider                   = guid{0x3589c92c, 0x63f3, 0x4367, [8]byte{0x99, 0xbb, 0xad, 0xa6, 0x53, 0xb7, 0x7c, 0xf2}}
	iidITextRangeProvider              = guid{0x5347ad7b, 0xc355, 0x46f8, [8]byte{0xaf, 0xf5, 0x90, 0x90, 0x33, 0x58, 0x2f, 0x63}}
)

// Interface IDs of the scroll, grid and table patterns.
var (
	iidIScrollProvider     = guid{0xb38b8077, 0x1fc3, 0x42a5, [8]byte{0x8c, 0xae, 0xd4, 0x0c, 0x22, 0x15, 0x05, 0x5a}}
	iidIScrollItemProvider = guid{0x2360c714, 0x4bf1, 0x4b26, [8]byte{0xba, 0x65, 0x9b, 0x21, 0x31, 0x61, 0x27, 0xeb}}
	iidIGridProvider       = guid{0xb17d6187, 0x0907, 0x464b, [8]byte{0xa1, 0x68, 0x0e, 0xf1, 0x7a, 0x15, 0x72, 0xb1}}
	iidIGridItemProvider   = guid{0xd02541f1, 0xfb81, 0x4d64, [8]byte{0xae, 0x32, 0xf5, 0x20, 0xf8, 0xa6, 0xdb, 0xd1}}
	iidITableProvider      = guid{0x9c860395, 0x97b3, 0x490a, [8]byte{0xb5, 0x2a, 0x85, 0x8c, 0xc2, 0x2a, 0xf1, 0x66}}
	iidITableItemProvider  = guid{0xb9734fa6, 0x771f, 0x4d78, [8]byte{0x9c, 0x90, 0x25, 0x17, 0x99, 0x93, 0x49, 0xcd}}
)

// ifaceSet is a set of interfaces, one bit per ifaceIndex.
type ifaceSet uint32

func (s ifaceSet) has(i ifaceIndex) bool { return s&(1<<i) != 0 }

func setOf(is ...ifaceIndex) ifaceSet {
	var s ifaceSet
	for _, i := range is {
		s |= 1 << i
	}
	return s
}

// rolePatterns is the fixed set of pattern interfaces that QueryInterface
// answers for an element of each role (UIA_DESIGN.md sections 4.2 and
// 5.1): the superset of the patterns that role can ever serve, whatever
// its state. GetPatternProvider (slice 6) decides from the current state
// which of these to hand out, and never hands out one outside the set. A
// role with no entry here, such as one added to Role later, gets none
// (it is exposed as Custom), and uia_test.go fails until it has a row.
var rolePatterns = [...]ifaceSet{
	RoleNone:          0, // not exposed
	RoleWindow:        0, // the host provider adds the Window pattern
	RoleGroup:         setOf(uiScroll),
	RoleLabel:         setOf(uiText), // the name says the text: no Value, or it is read twice
	RoleHeading:       setOf(uiText),
	RoleButton:        setOf(uiInvoke, uiExpandCollapse),
	RoleToggleButton:  setOf(uiToggle),
	RoleCheckBox:      setOf(uiToggle),
	RoleRadioButton:   setOf(uiSelectionItem),
	RoleTextField:     setOf(uiValue, uiText),
	RoleTextArea:      setOf(uiValue, uiText, uiScroll),
	RolePassword:      setOf(uiValue), // never Text (section 4.2)
	RoleSlider:        setOf(uiRangeValue),
	RoleProgressBar:   setOf(uiRangeValue),
	RoleList:          setOf(uiSelection, uiScroll),
	RoleListItem:      setOf(uiSelectionItem, uiInvoke, uiText), // Text: a document's items
	RoleTree:          setOf(uiSelection, uiScroll),
	RoleTreeItem:      setOf(uiExpandCollapse, uiSelectionItem),
	RoleTabList:       setOf(uiSelection),
	RoleTab:           setOf(uiSelectionItem),
	RoleTabPanel:      setOf(uiScroll),
	RoleMenuBar:       0,
	RoleMenu:          setOf(uiScroll),
	RoleMenuItem:      setOf(uiInvoke, uiExpandCollapse),
	RoleCheckMenuItem: setOf(uiToggle),
	RoleSeparator:     0,
	RoleDialog:        setOf(uiScroll), // no Window or Transform pattern (section 5.1)
	RoleAlert:         0,
	RoleComboBox:      setOf(uiExpandCollapse, uiValue),
	RoleScrollView:    setOf(uiScroll),
	RoleImage:         0,
	RoleTooltip:       0,
	RoleStatusBar:     0,
	RoleLink:          setOf(uiInvoke),
	RoleTable:         setOf(uiSelection, uiScroll, uiGrid, uiTable),
	RoleTableRow:      setOf(uiSelectionItem),
	RoleTableCell:     setOf(uiInvoke, uiGridItem, uiTableItem),
	RoleColumnHeader:  setOf(uiInvoke),
	RoleSpinButton:    setOf(uiRangeValue),
	RoleSplitPane:     setOf(uiRangeValue),
	RoleToolBar:       0,
	RoleTerminal:      setOf(uiValue, uiText, uiScroll), // Edit, Value read-only, like RoleTextArea
}

// ifacesOf is the fixed interface set of an element of role r: Simple and
// Fragment always, FragmentRoot for a window's root, and the role's
// pattern interfaces.
func ifacesOf(r Role, root bool) ifaceSet {
	s := setOf(uiSimple, uiFragment)
	if root {
		s |= setOf(uiFragmentRoot)
		if zzV == "advise" {
			s |= setOf(uiAdvise)
		}
	}
	if int(r) < len(rolePatterns) {
		s |= rolePatterns[r]
		if !root && r != RoleNone && r != RoleWindow {
			s |= setOf(uiScrollItem) // under a node that scrolls
		}
	}
	return s
}
