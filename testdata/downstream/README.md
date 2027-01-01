# Desktop consumers for regression testing

Small apps that use radgo the way an application does: through its exported
API, from their own modules. They are stand-ins, not copies of any product
repository with the same name.

```sh
scripts/downstream.sh                      # these apps, against this checkout
scripts/downstream.sh ../radterm ../other  # real consumer checkouts
```

| App | Coverage |
| --- | --- |
| RadEdit | Editing, file lifecycle, find and replace |
| RadQR | QR encoding, export and decoding of the rendered window |
| RadTable | CSV parsing, a large virtual table, filtering and sorting |
| RadTasks | A KV store with an index, transactions and a window |
| RadLab | One small task in each of many packages |

Each directory is a module of its own without a requirement on radgo, so it
builds only in the temporary `go.work` that the script writes. The root
module does not see them (`testdata` and nested modules are left out of
`./...` and of the module zip), and they need no `go.sum` and no `replace`.
Keep them at the `go` line of radgo's go.mod. An app belongs here when it
covers something the others and the package tests do not.
