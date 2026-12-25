# A WPF window that raises a UI Automation notification every two seconds,
# as a control for what Narrator says (radgo #544).
Add-Type -AssemblyName PresentationFramework, PresentationCore, WindowsBase
$window = New-Object System.Windows.Window
$window.Title = "Control"
$window.Width = 500
$window.Height = 300
$box = New-Object System.Windows.Controls.TextBox
$window.Content = $box
$script:n = 0
$timer = New-Object System.Windows.Threading.DispatcherTimer
$timer.Interval = [TimeSpan]::FromSeconds(2)
$timer.Add_Tick({
    $script:n++
    $peer = [System.Windows.Automation.Peers.UIElementAutomationPeer]::CreatePeerForElement($box)
    $peer.RaiseNotificationEvent(
        [System.Windows.Automation.Peers.AutomationNotificationKind]::ActionCompleted,
        [System.Windows.Automation.Peers.AutomationNotificationProcessing]::All,
        "control message $($script:n)", "TerminalTextOutput")
})
$window.Add_ContentRendered({ $box.Focus() | Out-Null; $timer.Start() })
$window.ShowDialog() | Out-Null
