# shop

A small shop backend in Go: one module, standard library only, money in int64 cents.

There are six independent packages: cart, pricing, tax, shipping, inventory and search.
No package imports another. Each package folder has a TASK.md with the exact rules,
a stub `<pkg>.go` to complete and a `<pkg>_test.go` that is the spec.

Work on one package and edit only its `<pkg>.go` file.
Check a package with: go test ./<pkg>/
