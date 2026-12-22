# The interface

How the pages are built, and why. The code is `ui/src`; the whole visual system is `ui/src/app.css` and `ui/src/parts.tsx`.

## Three readers

Every view was reviewed three times, once for each of the people who have to be satisfied by it.

| Reader | Asks | What it led to |
| --- | --- | --- |
| UX designer | Can someone get from "something is wrong" to the cause without knowing where to look? | Overview leads with the platform's own checks, because one broken provider explains a thousand broken resources. An object's page reads in the order it is debugged: state, conditions, what it hangs together with in Crossplane, then the object. The open tab is in the address. `/` reaches the filter. |
| UI designer | Does the same thing look the same everywhere, and does every column fit what it holds? | One stylesheet of tokens. A state is always a dot and a word; a count is always a total and how many are not ready; a time is always relative with the exact moment on hover. Every table declares its column widths. |
| Platform engineer | Is what I need to act on here, exact, and copyable? | Kind is shown with its API group, since `Bucket` exists in every provider. Lists show how long a resource has been not ready, not only its age. Package versions are split from their repository. Condition messages are shown whole. YAML has line numbers and the `kubectl` command that fetches the same object. |

## Rules

- **Quiet when well, loud when not, in lists.** A healthy row is a green dot and grey words; `True` sits on the same chip as `False`, in grey, so the two line up and only `False` is filled with colour. Red, bold and filled chips are spent only on what is wrong, so on a page of a hundred rows the eye lands on the three that matter. This is what gives a dense page its structure.
- **Colour means state.** Green, red and amber are used for health and nothing else. Links are the one other colour.
- **Three kinds of text, three looks.** Prose is the sans face. Names and other identifiers that are compared character by character or copied (names, groups, images) are monospace. Enums, values from a fixed set the API defines (`True`, `Namespaced`, `Warning`, `v1beta1`, a condition's reason), are monospace and, where they stand as a value of a field, sit on a chip. A reader can tell at a glance whether a word is a name someone chose, a value Kubernetes defines, or a sentence.
- **Three levels of heading and no more.** The page title, section titles with a one-line hint beside them, and small-caps field labels.
- **One line per row.** A cell truncates and carries its full text as a tooltip. The exceptions are messages, which wrap under their row at full width, because provider errors are long and a narrow column turns them into a ribbon.
- **Tables do not squeeze.** Each has a minimum width and scrolls sideways on its own below it.
- **Empty is shown as empty.** A dash for a field that has no value, so a blank cell never means "not loaded".
- **Tabs switch what is shown, segments switch how.** YAML and Events are tabs; Graph and Tree are a segment.

## Nothing moves that was not asked to

A reader who has found a button, a row or a number should find it in the same place after pressing something, and after the cluster changes under them.

- **A control stays under the pointer that pressed it.** What comes and goes with the numbers sits after the controls or on the far side of them, never before: the list's All / Not ready / Healthy are against the right edge of their strip, and the overview's grouping buttons come before the count they change. A tab's name takes the room of its bold spelling, so choosing one does not push the others.
- **A figure keeps its room, at any size of cluster.** Digits are all one width. A column of numbers is as wide as the largest number the cluster has for it, not the largest the filter leaves: the sidebar's two columns and the list's total are sized from the whole cluster, so they are in the same place at 900 resources and at 100,000, and before and after a filter. The figures in the overview's verdict have a width of their own, and the page keeps room for its scrollbar, so a filter that shortens the list does not shift the page sideways.
- **What changed is marked, not moved.** A figure whose value changes, after a click or because the cluster changed, is tinted where it stands for a moment and then fades (`Num` in `parts.tsx`). The tint is the text's own colour, thinned: it is not a state, so it does not use a state's colour.
- **Loading has the shape of what is loading.** The list's summary is the same strip before its numbers arrive.

## Every page opens the same way

A verdict, then the totals, then the detail. The verdict is one sentence in a card with a tick or an exclamation mark: "All 7 packages healthy", "1 of 12 APIs cannot be served", "1,244 resources report 8 distinct errors". Under it sit headline tiles, and under those the table. An object's page follows the same shape: its verdict is its state, its facts sit in the card, and a composite shows how many of the resources it composes are ready.

The resource list is the exception in size only: it is a working surface, so its verdict is one line above the table, and the filter counts beside it carry a faint bar each so the shape of the data shows before a filter is chosen.

Where a table has a count of resources per row (managed resources per provider, composites per API), the cell is a bar with its figures: length is the row against the largest, red is the part not ready.

## Charts

Charts are on Overview, where the question is "how much, and where", and nowhere a number in a table already answers it. The page is laid out the same whether the cluster is well or not, so nothing moves when something breaks, and every part is worth reading on a good day: it shows what exists and where it lives, not only what is broken.

- **The verdict** leads: one sentence, the totals beside it, and one thin bar of every resource split into healthy, unhealthy, not ready yet and switched off. It counts the workload: claims, composites, managed resources and whatever else composites compose, so its total is the sum of those figures. What Crossplane itself is made of (packages and their revisions, definitions, compositions, provider configs) is left to the platform checks and the inventory; the header counts everything read, and calls it objects.
- **What is running** is a map of tiles: one per provider, kind, API or namespace, whichever it is grouped by. A tile's area is how many resources it has and its colour is the share of them that is not ready, in four steps. Selecting a tile opens the resource list filtered to it, and to what is not ready when it has any. The map never draws more than 24 tiles: whatever has something not ready gets a tile first, then the largest, and the rest are added up in a last one. No tile is drawn smaller than one that holds its name, so areas are close to proportional, not exact; the figures on the tiles are. The grouping is kept in the address.
- **Platform** is always the same six lines, in the order one breaks the next: providers, functions, configurations, APIs, compositions, and what resources point at. Its heading says what all of it runs on: the version of Crossplane, read from the image of its Deployment, and the version the API server says it is. One that may not be read is a dash that says why when pointed at. Package versions are on the Packages page. A line that fails names the worst offender, links to it, and says how many resources behind it are not ready; the others open under it.
- **Last 24 hours** is a bar per hour: resources that became healthy drawn up, those that became unhealthy drawn down, on one scale. It tells a fresh problem from an old one. It is read from when each resource got into the state it is in now, because nothing here stores history: a resource that changed twice is counted once, where it ended up.
- **Most common errors**: the four most reported, each leading to the resources that report it. A composite that only says which of its resources it waits for ("Unready resources: bucket") is not counted as reporting an error, here or on the Errors page or among its own causes: that names where to look, and what is wrong is on those resources. "Unsynced resources: bucket" is the opposite case and stays an error: Crossplane could not apply that resource, which can block for good, and the resource may not exist to say so itself.
- **Ranked bars** under each count in the errors table.

"Quiet when well" is a rule for lists, where the job is to find the exception. A chart's job is to show the whole, so here healthy is green and present, and a healthy cluster is a green page with real numbers on it instead of an empty one.

The three chart colours (`--c-ok`, `--c-bad`, `--c-warn`) were checked for separation under colour-blind simulation in both light and dark, and are separate from the text colours for the same states, which are tuned for reading. Every bar has its figures in words beside it, and segments are separated by a gap, so nothing depends on colour alone.

There is no cluster-wide node graph. The graph of one composite and what it composes stays where it is useful, on that composite's page.

## Column widths

`Table` takes `cols`: a number is pixels, and a string such as `"2fr"` is a share of what the pixel columns leave. Pixel widths go to columns whose content has a known size (state, True/False, ages, counts); shares go to names, kinds and messages. Adding a column means deciding its width; there is no default.

Pages use the window's width, so no column is squeezed beside an empty one, and a table scrolls sideways only below about 1200 pixels.

## Filters

Every list has the same filter box (`ui/src/Filter.tsx`), and none of them explains itself in a placeholder: what can be filtered on is offered while typing.

- A word suggests the keys that start with it, with what each means. `nam` offers `name:` and `namespace:`. Where a key has a short spelling (`ns:`), the suggestion says so and both work.
- A key and a colon suggest its values among what the rest of the filter selects, with how many resources have each. The server answers from the same bitsets the list uses (`/api/v1/suggest`); the small lists (APIs, packages, errors) count their own rows.
- Tab takes a suggestion, Enter applies, and taking a value applies at once. A leading `-` excludes. A bare word looks in names.
- Keys are named after the column they filter.

## Resources are grouped the way Crossplane groups them

A kind alone says little: `Bucket` and `ProviderRevision` are not siblings. The list's sidebar groups by what a thing is in Crossplane (`category:`), with the kinds inside each group: claims, composite resources, managed resources, provider configs, packages, APIs, other Crossplane objects, and Kubernetes resources a composite composes. Packages and APIs are named as their pages are. Name is the first column after state, because it is what is being looked for.

The sidebar is ordered the way the question is asked: what kind of thing, is it well, whose is it, and then Crossplane's own cuts, folded until wanted: which provider reconciles it, which composition it was made from, which provider config it uses. Four rules hold for every section:

- **It is a map, and a map does not redraw itself when pointed at.** What a section lists, and in what order, comes from the whole cluster, never from the filter. A click changes counts and nothing else. An option the rest of the filter leaves empty stays in its place, greyed, with a zero: the way back to it is where it always was. Sections and categories fold only when their reader folds them.
- **It answers "what would I get".** A section's counts leave its own filter out, so with one namespace chosen the others are still there to add or to switch to. Values of one key add up (any of them); sections narrow each other.
- **A kind is its name and its group.** Providers reuse names such as Bucket, Cluster and Role across API groups, and those are different kinds: the sidebar counts them apart, shows the group where a name alone would not tell them apart, and filters with `kind:Bucket.s3.aws.upbound.io`, the way kubectl spells it. A bare `kind:Bucket` still means all of them.
- **A provider config is more than its name.** Nearly every one is called `default`, so the sidebar tells them apart by kind, group and namespace, and lists one that resources reference but that does not exist as "not found". `providerconfig:default` still means any config of that name.
- **A category and its kinds are one choice at two depths.** Choosing a kind replaces a chosen category and the other way round; kept together they would both have to hold, and usually nothing does. Both always count as if neither were chosen.
- **It says where to look.** Beside each total, in red, is how many of those are not ready. A value with nothing wrong has one grey number.
- **Weight follows the hierarchy.** A category is heavier than a kind inside it; names people chose (namespaces, providers) are monospace; states are listed worst first, and only `unhealthy` is coloured.
- **It shows what it is doing.** A section that is narrowing the list is marked, cannot be folded away, and has its own clear. A chosen value stays visible however far down its list it is.

## Getting to the problem

- A number that says "N not ready" is always a link to exactly those N.
- A table row leads where its name leads; the pointer and an accent bar on hover say so. The name stays a real link.
- The list has All / Not ready / Healthy in its summary.
- Every column heading of the list orders it, and the whole heading is the button. The list is always in some order (by namespace and name until asked otherwise), and the heading it is ordered by carries the arrow; selecting it again turns the order round, and the other headings show an arrow when pointed at. Ascending is how the column reads: names from a to z, states worst first, conditions False before True, and times shortest first, which is the most recent. Rows with nothing in the column come last either way. With `since:<1h` or `age:>30d` in the filter, what broke most recently and what has been broken longest are one click each. The order is in the address.
- A composite that is not ready says why at the top of its page: the reasons its parts give, grouped, with a count each and the one that can be acted on first. Its own conditions rarely say more than "not ready"; the cause is on its parts, often the same one many times over. A part that gives no reason is listed last, as waiting.
- A composite's page has "Show the first one" next to its not-ready count: it opens the tree on what is wrong with the first failing leaf selected.
- A composition says how its composites are spread over its revisions, and a composite says whether it is on the current one: after a change, which picked it up and which did not is the question, and it should not take opening each composite to answer.
- What resources point at that does not exist (a provider config, a composition, a revision, a function) fails a platform check on the overview, with how many of what points at it are not ready. Each resource says "(not found)" on its own page; added up, it is usually the reason many of them fail. Missing is only said where the kind that would hold the thing has been read in full: while it is still being listed, or where it may not be read, the page says so instead.
- "Not ready" means unhealthy or not ready yet. What is inactive on purpose (an old package revision, a managed resource definition nobody activated) is its own grey state and is never counted as a problem.

## Keeping the reader's place

Opening a resource from the list and going back returns to the same rows at the same scroll position, however many pages had been loaded. Following a link to the list starts it afresh. A detail drawer over the list was considered for the same purpose and rejected: an object's page, with its graph, does not fit in one.

## Pipelines

A composition, a composition revision and an operation open on a Pipeline tab: the steps in the order they run, the function each calls with its health, and each step's input on request. A step whose function is missing or not healthy is marked, because that is what stops everything the pipeline renders, and the YAML does not say it. Inputs are read from the API server when the tab opens; they are not kept in memory.

## The graph

The graph of one composite resource is a window onto a drawing that is often
larger than the screen (`ui/src/Viewport.tsx`). It moves the way a page does,
so nothing has to be learned:

| Input | Effect |
|---|---|
| Wheel, two-finger scroll | Move. Shift turns a vertical wheel sideways. |
| Drag | Move. A drag that ends on a node does not select it. |
| Ctrl or Cmd + wheel, trackpad pinch | Zoom about the pointer, 10% to 200%. |
| `+` `-` `1` `0`, arrow keys | Zoom, actual size, fit, move (when the graph has focus). |
| Map in the corner | Click or drag to jump. Shown only when the drawing does not fit. |
| Next not ready | Selects the next resource that is not ready and centres it. |

Three rules keep it from getting in the way:

- The wheel is never trapped. While part of the graph is still off screen the
  page scrolls; once the graph cannot move further the page scrolls on.
- It opens at actual size on the root, never zoomed to fit: a graph of 100
  resources fitted to the screen cannot be read.
- Below 40% names are dropped and nodes are filled with their state colour,
  so a fitted graph still shows where the red is.

The view is not kept in the address: selection is what gets shared, not a
pan position. Touch pinch is not handled.
