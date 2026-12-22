# A saved session is a stream of bytes the provider owns

A caller saves a session and restores it, on another machine if need be, through a stream whose format
only the provider reads: a gzipped tar for a dialect that keeps a session in files. The set of files a
CLI needs to resume changes between releases, and a missing one can fail silently, so a caller that
handled the files itself would have to know the dialect.

## Considered Options

- **A directory of files the caller archives.** Rejected: the caller can lose a file, and learns the CLI's layout.
- **A value holding the bytes.** Rejected: the whole copy sits in memory.
- **Zip.** Rejected: reading one needs random access, so a restore from a stream has to buffer it all.

## Consequences

- The library does not refuse a copy because of the CLI version that wrote it. The version is reported.
- The copy is as sensitive as the session: a transcript records tool output and any secret the session could read.
- The working copy is the caller's to keep, and has to be restored at the same path.
