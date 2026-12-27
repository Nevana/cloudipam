# Import and export

This guide loads networks into cloudipam from a file and exports them again, in
the web UI. It is for engineers who migrate or back up an estate. The file
formats and the rules are in [Import and export
formats](../reference/import-export-formats.md).

## Prerequisites

- A role that may create resources where you import, and read access to what you
  export.

## Import and export in the web UI

- Use **Import** next to *New org* in the Explorer, or press `I`. A side panel
  opens where you drop a file or paste its content. It runs the dry run at once
  and shows every item with its line, action and allocated CIDR, plus the error
  or the fields that differ. Changing an option checks the file again, and
  nothing is written until you press *Import N changes*. A file with more than
  1,000 resources shows its progress; the import goes on when you close the
  panel.
- **Templates:** the panel offers CSV, JSON and YAML templates. They start at
  the selected node and pass the dry run as they are.
- **Export:** **Export** on an org, block, stage or subnetwork downloads that
  subtree. *Export everything* in the import panel downloads all of it. Bindings
  are left out unless you tick *Include bindings*.

## Next steps

- [Import and export formats](../reference/import-export-formats.md)
- [Command line reference](../reference/cli.md)
