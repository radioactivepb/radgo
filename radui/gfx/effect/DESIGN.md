# How effects work

For whoever changes this package. How an app uses it is in the package
documentation.

## The way of a program

`radui/internal/shade` reads a program in one pass (`lex.go`, `macro.go`,
`parse.go`, `expr.go`) and makes a small tree of it (`tree.go`). Each target
is written from that tree: the processor's version (`code.go`, `run.go`),
SPIR-V for Vulkan (`spirv.go`), and text for Direct3D 11 and Metal (`text.go`).
Who draws with them is under "On the card".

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
targets agree in what one sees, not in the last bit. Two things can look
different: noise made from the sine of a large number, as in
`fract(sin(x) * 43758.5)`, has other grains on each card, and a float divided
by zero is infinite on some cards and anything on others.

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

## The cards' versions

- All numbers from outside are in one block of rows of four (`card.go`), laid
  out by us, so that it is the same for all three. Its first row has the size,
  since the cards count y from the top and GLSL from the bottom.
- Nothing from the program's text gets into what a driver reads. Names are
  made of numbers.
- Where a language has a gap, `text.go` writes a small function of ours. In
  HLSL the rows of a matrix are GLSL's columns, and products are turned round.
- HLSL can't assign to a part of a vector that is only known when the effect
  runs. A function with one `if` for each part does it. Nor can it to an element
  of an array in a struct: the array is copied out, changed, and copied back.
- Loops in HLSL are marked `[loop]`, or Direct3D's compiler writes them out turn
  by turn and takes seconds. Only a loop with `dFdx` inside has to be written
  out, so it is told how often. Above 512 turns the effect isn't for Direct3D.
- A loop that counts with a float also counts its turns: a card may take tiny
  steps for zero, and would never come to the end.
- Brackets go at most 20 deep, then a part gets a variable. Metal's compiler
  gives up at 256.
- Metal has no global variables that can change. The whole effect is a struct
  there, and its functions belong to it.

## Layers

A layer has two pictures: `last`, and `spare` for the next one. They change
places when it is drawn. So whoever reads a layer after it was drawn gets the
new picture, and whoever reads it before, itself included, the old one, without
a rule of its own. When the size changes, the old picture is scaled: a trail
goes on while a window is resized.

`Draw` aims at 8 ms a frame (`pace` in `draw.go`). It measures the cost of a
pixel, and chooses one of seven sizes, or for programs that take 50 ms even at
the smallest one of three more. It gets smaller at once, and larger only when
that fits well and a second has passed, or the picture would jump to and fro
between two sizes.

A program can cost a thousand times as much from one frame to the next, and the
app waits for the processor. So that gives a frame up after a quarter of a
second, and draws it smaller. What was drawn of it is forgotten: the layers
change back. If there is no smaller size, as with a layer of a fixed one, the
effect stands still for a few seconds before the next try.

## On the card

`Draw` asks whether its canvas is a `shade.Stage`, as package video asks for
`video.Canvas`. That of a window with a gpu renderer is one; a method on
`gfx.Canvas` is out of the question, since apps implement that. The Stage gives
programs (`NewPrograms`), pictures that stay from frame to frame, and draws a
program into a picture. `card.go` decides what is drawn when; how the renderer
does it is in `gfx/gpu/DESIGN.md`.

- Drivers need from a few milliseconds to seconds for a program, so they are
  made beside the window, and the processor draws until all of an effect's are
  there. The card then takes over the processor's pictures, and a trail goes on.
- `last` and `spare` are two pictures on the card. A frame that never got drawn
  (the window was resized, the card was busy) leaves `last` as it was: the
  picture that was to be the new one isn't Good, and the older one serves again.
  If the size changed in the same frame, the effect begins anew.
- A `Float` layer has 16 bits for each number on the card and 32 on the
  processor. Programs can't tell but by looking for it.
- The card says later how long a program took (`Making.Took`), and the same
  sizes as above follow from that.
- An effect is at home in one window. In another one it begins anew there, and
  `Render` always works on the processor: don't mix it with `Draw`.
- A card without room for the pictures is left alone for ten seconds.
- `Release`, or the garbage collector, gives the pictures and programs back.

### A program that suddenly asks for too much

Nobody can stop a card halfway through a frame. If that takes some seconds, the
driver gives up all that the app has on the card, and the windows with it. And
what a program costs can change from nothing to a minute within one frame, so
measuring the last one is no help. So each pixel has a **ration** of work
(`shade/ration.go`, and `ration.go` here):

- `Program.Work` is worked out when a program is compiled: what a pixel takes at
  least, at most, and outside of its long loops. Units are roughly those of
  `MaxCost`. A program that can't take much isn't rationed, and costs nothing
  extra.
- Long loops take their turns off the ration, which is a number in the block.
  When it is used up all loops end, and the pixel is discarded: it stays as
  it was. A loop that counts up with an int looks at the ration once, at its
  start, and gets an end that it can't pass. Any other looks in each turn.
  If such a loop begins with `if (i >= n) break`, that goes into its end too.
  On an Apple M5 a loop of next to nothing took 23 % longer with two comparisons
  in each turn. With one it is 18 % faster than without a ration.
- A loop with `dFdx` inside isn't counted, since neighbours have to stay
  together. It has 512 turns at most.
- The renderer draws a picture of known work a few times to find out how fast
  the card is (`Shop.Speed`). The picture grows until it takes 2 ms: a shorter
  time says more about how long a card takes to get started. Until the speed is
  known the processor draws the effects that have a ration, or they might get
  too little. If the card says no time, that ends after 60 tries, some seconds.
  Something else can keep the card busy just then, and it looks slower than it
  is. So while an effect has pixels that are short, the card is timed again every
  ten seconds, and the fastest run counts.
- The ration is such that a frame in which each pixel uses all of it takes 0.3 s
  at the most, and 0.1 s once the effect has been too much. An effect may take
  8 ms, so a pixel can have about thirty times as much as the average before it
  is short. A ray that grazes a shape needs that.
- The card counts the pixels that got done, so we know how many were short. If
  they are few, the ration grows: an effect may need much for some pixels and
  little for the rest. It grows only while a frame in which all of them need
  that much would take less than a second. Else the picture gets smaller. The
  larger ration stays until it is too much. So this costs one frame, in which
  those pixels are as they were in the one before.
- If pixels are short even at the smallest size, the effect stands still and
  tries again after a second, then two, up to eight. It stays on the card. The
  processor would be slower still, and the effect would have to begin anew.
- A program of which two frames wait in the card, one for 50 ms or more, isn't
  drawn until they are done (`Making.Behind`). Else many slow frames line up
  before the first one says how slow it was.

What is left: if other work slows the card down a lot, all these times grow
with it. And `Base`, the work outside of counted loops, isn't limited but by
`MaxCost`.

## Tests

- `TestEffect...` in `gfx/gpu/internal/paint` draw the same effect with the card
  and with the processor and compare each frame, also over a lost frame, a
  new size and a lost card.

- `TestVisuals` draws six visuals as people write them. With
  `EFFECT_PICTURES=folder` it saves them, to be looked at.
- `TestMade` writes programs at random that are right by their types.
  `TestBroken` damages such programs. `FuzzCompile` tries any text.
- Every program that a test draws is also written for the cards. On Windows and
  the Mac the system's compiler has to take it, and `spirv-val` checks SPIR-V
  where it is installed.
- `SHADE_CASES=folder` saves all of them together with the processor's pictures,
  for comparing with a card (`keep.go`).
