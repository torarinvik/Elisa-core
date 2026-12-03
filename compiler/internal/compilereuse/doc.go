/*
Package compilereuse lets a Stage0 build reuse a package's compiled archive when nothing the
compiler reads for that package has changed.

Go's build cache keys a package's compile on the whole archive of every package it imports.
An edit inside a function body changes the edited package's archive, so Go recompiles every
package that imports it, even though the importers read only the edited package's export
data, which such an edit leaves byte for byte the same. In this module an edit to a small
package imported by src/semantic therefore recompiles all of src/semantic.

The Stage0 build runs `go build -toolexec` with this package's command. For every compile of a
package outside the standard library, the command computes a key from everything that compile
reads, with each imported archive represented by the hash of its export data instead of its
whole contents:

  - the compiler's own identity (its `-V=full` output) and this command's executable;
  - the working directory and the environment variables that start with GO or CGO_;
  - every argument, with the per-action work directory, the output path and the build ID
    normalized, and `-c` (the number of compiler back-end workers, which Go's own cache keys
    also leave out because it does not change the output) dropped;
  - the contents of every source file, of the -embedcfg file and the files it names, of the
    -symabis file and of the -pgoprofile file;
  - the import configuration, with each package file replaced by its export-data hash.

When an earlier compile had the same key, the command writes that compile's archive with the
new build ID instead of running the compiler. The archive is then exactly what the compiler
would write, so Go's cache sees the importer's contents unchanged and does not recompile the
packages above it either. Any flag the command does not know, any other tool, any unreadable
input and any missing or damaged cache entry runs the real compiler instead.

Setting ELISA_COMPILE_REUSE_VERIFY=1 compiles anyway and fails the build when the reused
archive differs from the fresh one. ELISA_COMPILE_REUSE_DIR names the cache directory, which
keeps a few archives per package, and ELISA_COMPILE_REUSE_LOG names a file that receives one
line per decision. The Stage0 build leaves the command out when ELISA_COMPILE_REUSE=0.
*/
package compilereuse
