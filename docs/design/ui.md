# The interface

How the pages are built, and why. The code is `ui/src`; the whole visual system is `ui/src/app.css` and `ui/src/parts.tsx`.

## Three readers

Every view was reviewed three times, once for each of the people who have to be satisfied by it.

| Reader | Asks | What it led to |
| --- | --- | --- |
| UX designer | Can someone get from "something is wrong" to the cause without knowing where to look? | Overview leads with platform problems, because one broken provider explains a thousand broken resources. An object's page reads in the order it is debugged: state, conditions, what it hangs together with in Crossplane, then the object. The open tab is in the address. `/` reaches the filter. |
| UI designer | Does the same thing look the same everywhere, and does every column fit what it holds? | One stylesheet of tokens. A state is always a dot and a word; a count is always a total and how many are not ready; a time is always relative with the exact moment on hover. Every table declares its column widths. |
| Platform engineer | Is what I need to act on here, exact, and copyable? | Kind is shown with its API group, since `Bucket` exists in every provider. Lists show how long a resource has been not ready, not only its age. Package versions are split from their repository. Condition messages are shown whole. YAML has line numbers and the `kubectl` command that fetches the same object. |

## Rules

- **Colour means state.** Green, red and amber are used for health and nothing else. Links are the one other colour.
- **Identifiers are monospace.** Names, groups, images and versions: anything that is compared character by character or copied.
- **One line per row.** A cell truncates and carries its full text as a tooltip. The exceptions are messages, which wrap under their row at full width, because provider errors are long and a narrow column turns them into a ribbon.
- **Tables do not squeeze.** Each has a minimum width and scrolls sideways on its own below it.
- **Empty is shown as empty.** A dash for a field that has no value, so a blank cell never means "not loaded".
- **Tabs switch what is shown, segments switch how.** YAML and Events are tabs; Graph and Tree are a segment.

## Column widths

`Table` takes `cols`: a number is pixels, a string is any CSS width, and `0` takes what remains. Fixed pixel widths go to columns whose content has a known size (state, True/False, ages, counts). One column per table is `0`, and it is the one whose content varies most. Adding a column means deciding its width; there is no default.
