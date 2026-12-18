# encoding/jsonc test data

## JSONTestSuite.tar.gz

The `test_parsing` folder and `LICENSE` of JSONTestSuite,
https://github.com/nst/JSONTestSuite, commit
1ef36fa01286573e846ac449e8683f8833c5b26a (2024-11-22), MIT licence,
Copyright (c) 2016 Nicolas Seriot (the licence text is in the archive).
Made with:

    git clone --depth 1 https://github.com/nst/JSONTestSuite src
    cd src && tar --sort=name --owner=0 --group=0 --numeric-owner \
        -czf JSONTestSuite.tar.gz test_parsing LICENSE

Used by TestJSONTestSuite.

## jsonc-parser-cases.json

The 52 parse cases (assertValidParse and assertInvalidParse) of
`src/test/json.test.ts` in microsoft/node-jsonc-parser,
https://github.com/microsoft/node-jsonc-parser, commit
edc18ef86cf20f7190f41c15e92d57a7ff8acb4c, MIT licence, Copyright (c)
Microsoft:

    Copyright (c) Microsoft
    
    Permission is hereby granted, free of charge, to any person obtaining a copy
    of this software and associated documentation files (the "Software"), to deal
    in the Software without restriction, including without limitation the rights
    to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
    copies of the Software, and to permit persons to whom the Software is
    furnished to do so, subject to the following conditions:
    
    The above copyright notice and this permission notice shall be included in all
    copies or substantial portions of the Software.
    
    THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
    IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
    FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
    AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
    LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
    OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
    SOFTWARE.

Extracted with Node 22:

    node gen_jsonc_cases.mjs node-jsonc-parser/src/test/json.test.ts > jsonc-parser-cases.json

Used by TestNodeJSONCParser. `go test` needs neither Node nor the network.
