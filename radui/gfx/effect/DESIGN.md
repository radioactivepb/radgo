# How effects work

For whoever changes this package. How an app uses it is in the package
documentation.

## The way of a program

`radui/internal/shade` reads a program in one pass (`lex.go`, `macro.go`,
`parse.go`, `expr.go`) and makes a small tree of it (`tree.go`). Each target
is written from that tree. Today there is one, for the processor (`code.go`,
`run.go`); the graphics card's formats follow (#709).

All that is hard is done before the tree, so that no target has to do it
again, and all agree:

- An expression in the tree has no side effects. `a[i++] = f(x) + g(y)`
  becomes several statements, in GLSL's order. `&&`, `||` and `?:` become an
  `if` when their second half does something.
- Types are settled. A conversion from int to float is a node.
- Functions that one of the targets lacks are written in the language itself
  (`preludes` in `builtin.go`).
- Every loop has a limit that is known (`loop.go`), and there is no recursion,
  so the most that a pixel can cost is a number. A program above `MaxCost` is
  refused. That matters most on a graphics card, where an endless program
  stops the whole desktop until the driver is reset.

## What GLSL leaves open

GLSL lets each card do what it likes in these cases. We don't, because then an
effect would look right on one machine only, and because a program can come
from someone the user doesn't know: it must not see memory it wasn't given.

| Case | What happens |
|---|---|
| A variable without a value | zero |
| A function that ends without `return` | zero |
| An index beyond an array, vector or matrix | the nearest element |
| A whole number divided by 0, or its rest | zero |
| A float too large for int or uint | the nearest that fits |
| No number (NaN) as an int, or stored in a layer | zero |
| `min` and `max` with NaN | the other number |
| Shifts by 32 or more | the lowest 5 bits count |
| `atan(0, 0)` | zero |
| Infinity stored in a `Float` layer | 65504, the most that 16 bits hold |

Sines, powers and the like are approximations, here and on every card. Two
targets agree in what one sees, not in the last bit.

## The processor's version

The machine in `run.go` works on 64 pixels at a time, 32 in each of two rows.
Two rows, since `dFdx` and `dFdy` take the difference of neighbours. A register
is 64 numbers, and an instruction is one Go loop over them, so what it costs to
find the next instruction is shared by 64 pixels.

- Pixels that go different ways share the code: a mask says for which the
  instructions count. A side of an `if` that no pixel takes is jumped over.
- Calls are put in place, so there is no stack.
- A variable declared inside a block is written without the mask, since
  nothing outside the block can see it.
- Constants are worked out by the same machine when the program is compiled.
  So a constant can't differ from the same thing worked out later.

Rows are shared out among goroutines through a counter, a few at a time, so
that a costly part of the picture doesn't hold up one of them.

## Layers

A layer has two pictures: `last`, and `spare` for the next one. They change
places when it is drawn. So whoever reads a layer after it was drawn gets the
new picture, and whoever reads it before, itself included, the old one, without
a rule of its own. When the size changes, the old picture is scaled: a trail
goes on while a window is resized.

`Draw` aims at 8 ms a frame (`pace` in `draw.go`). It measures the cost of a
pixel, and chooses one of seven sizes. It gets smaller at once, and larger only
when that fits well and a second has passed, or the picture would jump to and
fro between two sizes.

## Tests

- `TestVisuals` draws six visuals as people write them. With
  `EFFECT_PICTURES=folder` it saves them, to be looked at.
- `TestMade` writes programs at random that are right by their types.
  `TestBroken` damages such programs. `FuzzCompile` tries any text.
