package api

// notBuilt answers the operations that are in openapi.yaml and not built
// yet with a 501 not_implemented, after authenticating them like any other
// route (assumption 28 of https://github.com/nebari-dev/nebi/issues/737).
// It is embedded in handlers, so it is the list of what is not built.
//
// To add an operation: add it to openapi.yaml, run make swagger, give
// apitest.Stub its function, and either build it as a method of *handlers
// in a file of its own or, to build it later, add its method here. To
// build an operation listed here, add its method on *handlers in a file of
// its own and delete it here: TestNotBuilt fails while both exist, and
// checks that exactly the methods here answer 501.
//
// Every operation of the spec is built, so it has no method now.
type notBuilt struct{}
