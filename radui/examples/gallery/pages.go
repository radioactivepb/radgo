package main

import (
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

// page is one entry of the list at the left.
type page struct {
	section string // the heading it is listed under
	title   string
	icon    widget.Icon
	about   string
	demos   []demo
}

// demo is one variant of a widget: build is what runs and what is shown.
type demo struct {
	title string
	note  string
	build func(*gallery) widget.Widget
}

func pages() []page {
	return []page{
		{"Basics", "Buttons", icon.Check, "Things to press. A button's label is also its name for screen readers.", []demo{
			{"Kinds of button", "One primary button for the main action of a view.", demoButtons},
			{"Icons", "An icon button needs a label: it is the tooltip and the name read out.", demoIconButtons},
			{"Buttons with menus", "A menu button only opens its menu. A split button has a main action too.", demoMenuButtons},
			{"Chips", "Small toggles, for filters and tags.", demoChips},
			{"Toolbar", "A row of buttons that moves what doesn't fit into a menu.", demoToolbar},
			{"Actions", "One command shown as a button and a menu item. Disabling it greys both.", demoActions},
		}},
		{"Basics", "Text", icon.Edit, "Labels, headings and styled runs of text.", []demo{
			{"Labels", "", demoLabels},
			{"Rich text", "Spans with styles and links in one wrapping block.", demoRichText},
		}},
		{"Basics", "Icons and pictures", icon.Image, "Line icons drawn as vectors, and bitmaps.", []demo{
			{"The icon set", "Hover for the name. An icon takes the colour of the text around it.", demoIcons},
			{"Pictures", "An Image shows a picture the program has. AsyncImage loads it off the UI goroutine and keeps it in a cache.", demoImages},
			{"Avatars", "Initials on a colour made from the name.", demoAvatars},
			{"Zoom and pan", "Wheel, pinch or keys zoom; drag pans.", demoZoomView},
		}},
		{"Input", "Text fields", icon.Edit, "Fields for typing.", []demo{
			{"One line", "Placeholder, and an error shown under the field.", demoTextFields},
			{"Password and search", "", demoPasswordSearch},
			{"Several lines", "", demoTextArea},
			{"Numbers and suggestions", "A combo box takes any text and offers a list.", demoSpinCombo},
		}},
		{"Input", "Choices", icon.Check, "Picking one, some or none.", []demo{
			{"Check boxes and switches", "The third state says that some of the parts are on.", demoChecks},
			{"One of several", "Radio buttons for a few choices seen at once, a segmented control for views of the same thing.", demoRadio},
			{"Drop-down lists", "DropdownOf holds values of your own type, not only strings.", demoDropdowns},
		}},
		{"Input", "Sliders and progress", icon.Settings, "Values on a line, and how far along something is.", []demo{
			{"Sliders", "Horizontal and vertical.", demoSliders},
			{"Progress and spinner", "A negative value means progress of unknown length.", demoProgress},
			{"Media controls", "Seek bar, volume and transport buttons.", demoMedia},
		}},
		{"Input", "Pickers", icon.Calendar, "Dates, times and colours.", []demo{
			{"Date field", "Typed or picked, written the locale's way.", demoDateField},
			{"Calendar and date picker", "", demoCalendar},
			{"Time", "", demoTime},
			{"Colour", "The button opens the picker in a popover.", demoColour},
		}},
		{"Input", "Forms and values", icon.FileText, "Labelled rows, help text, checks before sending, and values shared by widgets.", []demo{
			{"Form", "Help is read out with its field. Validate is run by ValidateAll.", demoForm},
			{"Bound values", "Widgets bound to one Value stay equal.", demoValues},
		}},
		{"Layout", "Rows and grids", icon.Grid, "Where things go. Rows and columns share space by Grow; a grid lines up columns.", []demo{
			{"Rows, spacers and separators", "", demoRows},
			{"Wrapping", "Children that don't fit go to the next line.", demoWrap},
			{"Grid", "", demoGrid},
			{"Stack", "Children over each other, here a badge on a button.", demoStack},
		}},
		{"Layout", "Cards and settings", icon.Home, "Groups with a title.", []demo{
			{"Card", "", demoCard},
			{"Expander", "", demoExpander},
			{"Settings rows", "A label and a line about it, with a control at the end.", demoSettingsRows},
			{"Settings view", "Pages of sections with a search field over all of them.", demoSettingsView},
		}},
		{"Layout", "Split and scroll", icon.Menu, "Areas the user resizes.", []demo{
			{"Split view", "Drag the line, or focus it and use the arrow keys.", demoSplit},
			{"Panes", "Any number of areas, with smallest sizes.", demoPanes},
			{"Scroll view", "", demoScroll},
		}},
		{"Navigation", "Tabs", icon.FileText, "Several views in one place.", []demo{
			{"Tabs", "The strip can be on any side.", demoTabs},
			{"Document tabs", "Tabs the user opens, closes and reorders, each with its page.", demoDocTabs},
			{"Tab bar alone", "The strip without pages, for a program that draws its own.", demoTabBar},
		}},
		{"Navigation", "Moving between pages", icon.Forward, "Sidebars, drill-down pages and steps. This program's own list is a NavView.", []demo{
			{"Sidebar", "Icons with labels; it folds to icons when narrow.", demoNavView},
			{"Page stack", "Pages that open over each other, with Back.", demoPageStack},
			{"Breadcrumb", "The path to where you are.", demoBreadcrumb},
			{"Wizard", "Steps that must be answered before the next.", demoWizard},
		}},
		{"Navigation", "Window bars", icon.Menu, "The strips at the edges of a window.", []demo{
			{"Menu bar and status bar", "On macOS a window's menu bar is shown at the top of the screen.", demoMenuBar},
			{"Title bar", "For a window that draws its own, opened with CustomTitleBar.", demoTitleBar},
		}},
		{"Data", "Lists and grids", icon.Menu, "Long lists: only the rows in view are made.", []demo{
			{"List", "Ten thousand rows.", demoList},
			{"List of your own values", "ListOf keeps the selection by key, not by row number.", demoListOf},
			{"Grid view", "Tiles that flow to the width.", demoGridView},
		}},
		{"Data", "Tables and trees", icon.Grid, "Columns and hierarchies.", []demo{
			{"Table", "Click a heading to sort; drag to move or resize a column.", demoTable},
			{"Table of your own values", "", demoTableOf},
			{"Tree", "With check boxes, a parent shows when only some are checked.", demoTree},
			{"Tree table", "", demoTreeTable},
		}},
		{"Data", "Charts", icon.Image, "Package widget/chart. The pointer reads out the values.", []demo{
			{"Lines", "", demoLineChart},
			{"Bars and donut", "", demoBarDonut},
			{"Gauge and sparkline", "", demoGauge},
		}},
		{"Documents", "Markdown and rich text", icon.FileText, "Formatted text, shown and edited.", []demo{
			{"Markdown", "Type on the left; the preview follows and scrolls along.", demoMarkdown},
			{"Document view", "Blocks built by the program, from any source.", demoDocView},
			{"Rich editor", "", demoRichEditor},
		}},
		{"Documents", "Code and differences", icon.Edit, "For text that is a program.", []demo{
			{"Code editor", "Line numbers, several cursors, and colours from package widget/syntax.", demoCodeEditor},
			{"Differences", "", demoDiff},
			{"Find and replace", "Ctrl+F in the field, or the button.", demoFindBar},
		}},
		{"Overlays", "Dialogs", icon.Info, "Questions over the window. Escape answers no.", []demo{
			{"Ready-made dialogs", "", demoDialogs},
			{"Your own dialog", "Any widgets for the body, and your own buttons.", demoOwnDialog},
			{"Files", "The system's own file dialog.", demoFileDialog},
		}},
		{"Overlays", "Menus and popovers", icon.Menu, "Things that open over a widget.", []demo{
			{"Context menu", "Right click, or the Menu key or Shift+F10 when it has the focus.", demoContextMenu},
			{"Popover and tooltip", "", demoPopover},
			{"Command palette", "Every command by name.", demoPalette},
			{"Shortcuts", "An editor for the keys of your actions.", demoShortcuts},
		}},
		{"Overlays", "Messages", icon.Mail, "Telling the user something.", []demo{
			{"Toasts", "Short messages that go away, some with an action.", demoToasts},
			{"Banners and badges", "", demoBanners},
			{"Empty state", "What to show where there is nothing yet.", demoEmptyState},
			{"Tasks", "Work off the UI goroutine, with progress and Cancel.", demoTasks},
			{"Update prompt", "Package widget/updateprompt. This one installs nothing.", demoUpdate},
		}},
		{"Desktop", "Inner windows", icon.Grid, "Several documents or tools at once.", []demo{
			{"Desk", "Drag the title bar, resize by the edges, Ctrl+F6 moves between windows.", demoDesk},
			{"Docking", "Drag a tab to move a panel to a side or into another group.", demoDock},
		}},
		{"Desktop", "Terminal and emoji", icon.Code, "Packages widget/terminal and widget/emojipicker.", []demo{
			{"Terminal output", "Reads ANSI colours. terminal.NewView runs a shell in the same way.", demoTerminal},
			{"Terminal", "Runs your system's shell inside the program.", demoTerminalView},
			{"Emoji picker", "", demoEmoji},
		}},
		{"Desktop", "Drawing and video", icon.Play, "Your own pictures.", []demo{
			{"Drawing", "Paint with the Painter; it scales with the window.", demoDrawing},
			{"Effects", "Package widget/effectview: a moving background from a small program.", demoEffect},
			{"Video", "Package widget/videoview shows pictures from a player or from the program. widget/playerview adds the controls; run radui/examples/player to try it with a file.", demoVideo},
			{"Inspector", "Package widget/inspect: layout and screen reader facts about what is under the pointer.", demoInspector},
		}},
	}
}
