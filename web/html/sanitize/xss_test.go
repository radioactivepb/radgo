package sanitize

import (
	"strings"
	"testing"
)

// sanitizeXSSVectors are hostile inputs from the OWASP XSS filter evasion
// cheat sheet, DOMPurify's mutation XSS and namespace confusion reports,
// and html5sec.org. Every one must come out with no script-capable
// markup under every preset (sanitizeCheck checks the parsed output);
// text that merely reads "onerror=" is fine.
var sanitizeXSSVectors = []string{
	// Plain scripts and handlers.
	`<script>alert(1)</script>`,
	`<SCRIPT SRC=//x.example/x.js></SCRIPT>`,
	`<img src=x onerror=alert(1)>`,
	`<IMG SRC=JaVaScRiPt:alert('XSS')>`,
	`<body onload=alert(1)>`,
	`<svg/onload=alert(1)>`,
	`<details open ontoggle=alert(1)>`,
	`<a href="x" onmouseover="alert(1)">x</a>`,
	`<b o\nnclick=alert(1)>x</b>`,
	`<input autofocus onfocus=alert(1)>`,
	`<video><source onerror=alert(1)></video>`,
	`<marquee onstart=alert(1)>`,
	// javascript: URLs with obfuscation.
	`<a href="javascript:alert(1)">x</a>`,
	`<a href="JAVASCRIPT:alert(1)">x</a>`,
	`<a href=" javascript:alert(1)">x</a>`,
	`<a href="&#x20;javascript:alert(1)">x</a>`,
	`<a href="java	script:alert(1)">x</a>`,
	"<a href=\"java\nscript:alert(1)\">x</a>",
	"<a href=\"java\rscript:alert(1)\">x</a>",
	`<a href="java&#9;script:alert(1)">x</a>`,
	`<a href="java&#x0A;script:alert(1)">x</a>`,
	`<a href="java&Tab;script:alert(1)">x</a>`,
	`<a href="java&NewLine;script:alert(1)">x</a>`,
	`<a href="&#106;&#97;&#118;&#97;&#115;&#99;&#114;&#105;&#112;&#116;&#58;alert(1)">x</a>`,
	`<a href="&#0000106&#0000097&#0000118&#0000097&#0000115&#0000099&#0000114&#0000105&#0000112&#0000116&#0000058alert(1)">x</a>`,
	`<a href="&#x6A&#x61&#x76&#x61&#x73&#x63&#x72&#x69&#x70&#x74&#x3A;alert(1)">x</a>`,
	`<a href="javascript&colon;alert(1)">x</a>`,
	`<a href="&#1;javascript:alert(1)">x</a>`,
	"<a href=\"\x01\x02javascript:alert(1)\">x</a>",
	"<a href=\"javascript\x00:alert(1)\">x</a>",
	`<a href="vbscript:msgbox(1)">x</a>`,
	`<a href="data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==">x</a>`,
	`<a href="DATA:text/html,<script>alert(1)</script>">x</a>`,
	`<a href="jav&#x09;ascript:alert(1)">x</a>`,
	`<a href="javascript://%0Aalert(1)">x</a>`,
	`<a href="javas\u0000cript:alert(1)">x</a>`,
	`<a href="\x6Aavascript:alert(1)">x</a>`,
	`<a href=javascript:alert(1)>x</a>`,
	`<form action="javascript:alert(1)"><button formaction="javascript:alert(1)">x</button></form>`,
	`<img src="data:image/svg+xml;base64,PHN2ZyBvbmxvYWQ9YWxlcnQoMSk+">`,
	`<img srcset="javascript:alert(1) 1x, x.png 2x">`,
	`<img srcset=",,,javascript:alert(1),,, 1x">`,
	`<img srcset="data:image/svg+xml,<svg/onload=alert(1)> 1x">`,
	`<img src="x" srcset="x 1x,javascript:alert(1) 2x">`,
	`<blockquote cite="javascript:alert(1)">q</blockquote>`,
	`<a href="https:javascript:alert(1)">x</a>`,
	`<a xlink:href="javascript:alert(1)">x</a>`,
	`<a href="&#x6a;avascript&#x3a;alert(1)">x</a>`,
	// Styles.
	`<div style="background:url(javascript:alert(1))">x</div>`,
	`<div style="width:expression(alert(1))">x</div>`,
	`<div style="color:red;background-image:url('x')">x</div>`,
	`<div style="color: re\64">x</div>`,
	`<div style="color:image-set('javascript:alert(1)' 1x)">x</div>`,
	`<div style="-moz-binding:url(x)">x</div>`,
	`<div style="behavior:url(x.htc)">x</div>`,
	`<div style="color:red;}</style><script>alert(1)</script>">x</div>`,
	`<span style="color: var(--x)">x</span>`,
	`<style>@import 'x.css';</style>x`,
	// Mutation XSS (DOMPurify history, Gareth Heyes, Michał Bentkowski).
	`<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
	`<svg></p><style><a id="</style><img src=1 onerror=alert(1)>">`,
	`<svg><p><style><a id="</style><img src=1 onerror=alert(1)>">`,
	`<math><mtext><table><mglyph><style><!--</style><img title="--&gt;&lt;img src=1 onerror=alert(1)&gt;">`,
	`<math><mtext><h1><a><h6></a></h6><mglyph><svg><mtext><style><a title="</style><img src onerror=alert(1)>"></style></h1>`,
	`<form><math><mtext></form><form><mglyph><style></math><img src onerror=alert(1)>`,
	`<math><mi><table><mglyph><svg><mtext><textarea><path id="</textarea><img onerror=alert(1) src=1>">`,
	`<svg><style><img src=x onerror=alert(1)></style></svg>`,
	`<svg><foreignObject><img src=x onerror=alert(1)></foreignObject></svg>`,
	`<math><annotation-xml encoding="text/html"><img src=x onerror=alert(1)></annotation-xml></math>`,
	`<svg><a xlink:href="javascript:alert(1)"><text>x</text></a></svg>`,
	`<svg><script>alert(1)</script></svg>`,
	`<svg><![CDATA[><img src=x onerror=alert(1)>]]></svg>`,
	`<xmp><img src=x onerror=alert(1)></xmp>`,
	`<textarea><img src=x onerror=alert(1)></textarea>`,
	`<title><img src=x onerror=alert(1)></title>`,
	`<iframe><img src=x onerror=alert(1)></iframe>`,
	`<noembed><img src=x onerror=alert(1)></noembed>`,
	`<noframes><img src=x onerror=alert(1)></noframes>`,
	`<plaintext><img src=x onerror=alert(1)>`,
	`<template><img src=x onerror=alert(1)></template>`,
	`<select><template><style><img src=x onerror=alert(1)></style></template></select>`,
	`<a title="&lt;/a&gt;&lt;img src=x onerror=alert(1)&gt;">x</a>`,
	`<p title="</p><img src=x onerror=alert(1)>">x</p>`,
	`<!--><img src=x onerror=alert(1)>-->`,
	`<!-- --!><img src=x onerror=alert(1)> -->`,
	`<!--<img src="--><img src=x onerror=alert(1)//">`,
	`<?xml ><img src=x onerror=alert(1)>?>`,
	`<table><tr><td><style><img src=x onerror=alert(1)></style>`,
	`<table><style><img src=x onerror=alert(1)></style></table>`,
	`<table><a href="javascript:alert(1)">x</a><tr><td>y`,
	`<p><table><p>x</table>`,
	`<a href="https://e.com/"><a href="javascript:alert(1)">x</a></a>`,
	`<b><p>x</b>y</p>`,
	`<pre>` + "\n\n" + `x</pre>`,
	`<listing>` + "\n" + `<img src=x onerror=alert(1)></listing>`,
	`<object data="javascript:alert(1)"></object>`,
	`<embed src="javascript:alert(1)">`,
	`<base href="javascript:/">`,
	`<meta http-equiv="refresh" content="0;url=javascript:alert(1)">`,
	`<link rel=import href=x>`,
	`<isindex action=javascript:alert(1) type=image>`,
	`<image src=x onerror=alert(1)>`,
	`<img src=x:alert(1) onerror=eval(src)>`,
	`<a href="x" is="evil-el">x</a>`,
	`<</p>img src=x onerror=alert(1)>`,
	`<scr<script>ipt>alert(1)</scr</script>ipt>`,
	`<<script>script>alert(1)<</script>/script>`,
	`<img """><script>alert(1)</script>">`,
	`<a href="https://e.com/" style="position:fixed;top:0;left:0;width:100%;height:100%">x</a>`,
	`</textarea><img src=x onerror=alert(1)>`,
	`<svg><desc><svg><foreignObject><b>x</b></foreignObject></svg></desc></svg>`,
	`<select><option><img src=x onerror=alert(1)></option></select>`,
	`<math><style><img src=x onerror=alert(1)></style></math>`,
	`<svg></svg><style><img src=x onerror=alert(1)></style>`,
	`<keygen autofocus onfocus=alert(1)>`,
}

func TestSanitizeXSSVectors(t *testing.T) {
	presets := map[string]*Policy{"Basic": Basic(), "UGC": UGC(), "StrictText": StrictText()}
	withData := UGC()
	withData.AllowDataImages = true
	presets["UGC+data"] = withData
	for name, p := range presets {
		for _, in := range sanitizeXSSVectors {
			out := sanitizeMust(t, p, in)
			low := strings.ToLower(out)
			for _, bad := range []string{"<script", "<style", "<svg", "<math", "<iframe", "<!--"} {
				if strings.Contains(low, bad) {
					t.Errorf("%s: %q -> %q contains %q", name, in, out, bad)
				}
			}
		}
	}
}

// Text that only looks like markup stays text.
func TestSanitizeEscapedTextStaysText(t *testing.T) {
	in := `&lt;img src=x onerror=alert(1)&gt;`
	if got := sanitizeMust(t, Basic(), in); got != in {
		t.Errorf("got %q", got)
	}
}
