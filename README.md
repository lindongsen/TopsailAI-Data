[繁體中文](README.zh-TW.md)

# TopsailAI Data

Keep everything you write down in one place, and still find it a year later.

## Who it is for

| You are | You want | Data gives you |
|---|---|---|
| A person who writes things down all day | One habit instead of five apps | One place for notes and files, with the same actions for both |
| Someone who saves reference material | To find a document again without remembering where it went | Search by label, or by a word in the name |
| A person who keeps a work journal | To look back over months of entries | A list you can order by time, and a description on every entry |
| Anyone who has ever deleted the wrong thing | To undo a mistake | Setting something aside is reversible, and clearing it out is a separate step |

## The problem

Notes pile up in different places. A thought goes into a chat with yourself, a
document goes into a folder, a screenshot goes onto the desktop, and a link goes
into a bookmark you will never open again. Each of those places works fine on the
day you use it. The trouble starts months later, when you remember that you wrote
something down and cannot remember where.

The usual answers each cost more than the problem.

- **Keep everything in one big folder.** Now you have a folder with four hundred
  files in it and no idea which one you want. The name of a file is the only thing
  you can search, and you did not name it well at the time.
- **Use a notes app.** It holds your notes, but not the documents and pictures
  that go with them, so you end up with two places again. Getting everything back
  out later depends on that app still existing.
- **Rely on memory.** It is the cheapest option and the one that fails first.

You wanted to find one thing you wrote down. You ended up with another place to
search.

## What Data does

Data keeps every item with a short description attached, and keeps that
description apart from the contents.

- **One place for notes and files alike.** A note you typed and a document you
  brought in are the same kind of item. They get the same name, the same
  description, the same labels, the same place in your structure, and the same
  actions.
- **The description is kept apart from the contents.** You can search, sort,
  relabel and reorganise without opening a single file. Finding something does
  not mean reading everything first.
- **Nothing disappears in one step.** Setting an item aside keeps its contents
  and can be undone. Clearing it out for good is a separate, deliberate action,
  and it can be previewed before anything is removed.
- **It stays yours.** What you save is ordinary files in an ordinary folder on
  your own disk. You can open them without this tool, copy them, back them up,
  and read them in ten years.

## Three ways people use it

**Capturing something during the day.** A thought, a quote, a decision you just
made. You write it down, give it a line saying what it is, and put a label on it.
The whole thing takes a few seconds, which is short enough that you actually do
it.

**Finding something from months ago.** You remember writing down how a particular
problem was solved. You search for a word in its name or for a label you put on
it, or you order the list by the time you saved things, and the entry comes back
with the description you wrote at the time.

**Tidying up without fear.** A project is over and you want the space back. You
set the old items aside first, which is reversible. Later you ask what would be
cleared out, look at the list, and only then let it go.

## Common scenarios

**A project is over and you want the space back.**

```mermaid
flowchart TD
    A["A project is over"] --> B["Set the old items aside"]
    B --> C{"Want them back?"}
    C -->|"Yes"| D["Bring them back. Nothing was lost"]
    C -->|"No"| E["Ask what would be cleared out"]
    E --> F["Look at the list"]
    F --> G["Only then let them go"]
```

**A note and a document are about the same thing.**

```mermaid
flowchart LR
    A["A note you typed"] --> C["One kind of item"]
    B["A document you brought in"] --> C
    C --> D["A name, a description, labels, a place"]
    D --> E["The same actions for both"]
```

**You want one item somewhere else.**

```mermaid
flowchart LR
    A["You want one item somewhere else"] --> B["Take it out whole as a single archive"]
    B --> C["Put it back there"]
```

**You need a place for a kind of work.**

```mermaid
flowchart TD
    A["You need a place for a kind of work"] --> B["Give it a store of its own"]
    B --> C["That store keeps to itself"]
    C --> D["What it stands for, and who may reach it, is decided outside"]
```

## The journey

```mermaid
flowchart LR
    A["Something worth keeping"] --> B["Write it down or bring the file in"]
    B --> C["Add a line saying what it is"]
    C --> D["Put a label on it"]
    D --> E["Months later, search for it"]
    E --> F["It comes back with your own description"]
    F --> G["Read it, or move it somewhere new"]
```

## What makes it different

- **The description is not the contents.** Most tools make you open a file to
  find out what it was. Here the description is a first-class part of the item,
  so you can work with a hundred items without opening any of them.
- **Setting aside is not deleting.** The two are separate actions with separate
  consequences, so the reversible one is the easy one to reach for.
- **Your files stay ordinary files.** Nothing is packed into a format only this
  tool understands. If you stop using it, you still have everything.
- **One habit covers both.** Notes and documents behave the same way, so you do
  not have to remember which rule applies to which kind of thing.

## What you can do today

- Write a note, or bring in a file you already have.
- Give an item a name, a description, labels, and a place in your structure.
- Find items by label, or by a word in the name. Order the list by when you saved them.
- Read an item, or read just part of a large one.
- Move an item, change its labels, correct its description.
- Set an item aside, and bring it back later.
- Ask what would be cleared out, look at the answer, then clear it out.
- Take an item out whole as a single archive, and put one back.

## How nothing is lost by accident

Three separate safeguards stand between a mistake and a lost file.

| Safeguard | What it means for you |
|---|---|
| Setting aside keeps the contents | The file is still there while the item is set aside, so bringing it back costs nothing |
| Clearing out is a separate step | Nothing is removed as a side effect of tidying up; you have to ask for it |
| A preview comes first | You see the list of what would go before anything goes |

An item that has been set aside also keeps its description for a while after its
contents are gone, so you can still see what it was and when it went.

## Supported platforms

Linux and macOS. Windows is not there yet: the lock that keeps two changes from
landing on the same item at the same time is not implemented on it. The rules
about which names are allowed, how deep your structure may go, and how a path is
resolved are the same everywhere, so the difference between platforms is a set
of file naming rules rather than a second implementation.

## Status

Available. Everything described above works today, and is tested at every level,
including deliberately hostile cases.

Your data lives in ordinary files on your own computer. The tool can also run as
a shared service, where each person gets their own store that no one else can
see, and items can be moved between the two.

The shared service can hold as many separate stores as you need, and each one
keeps to itself. What a store stands for — your own, a project's, a team's, a
company's — and who may reach which one, is decided outside the tool. The tool
only keeps the stores apart; it does not decide what they mean or who belongs
to which.

You can also choose to keep nothing on your own computer. Turn on cloud-only
and every action goes to the shared service instead, with no local copy to
manage and nothing to tidy up afterwards. There is only one place to look, so
you never have to say which one you meant.

Keeping the contents in cloud storage is designed but not released. It describes
intended behaviour and is not a promise of the current build. Because the
description and the contents are already kept apart, adding it does not change
how you use the tool.

## License

MIT. See LICENSE. Questions and reports are welcome through the repository's
issue tracker.

Developers: see src/topsailai_data/docs/DESIGN.md.
