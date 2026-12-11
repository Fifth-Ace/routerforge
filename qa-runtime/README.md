# Browser regression tests

Build the required Svelte production and component bundles with the pinned frontend dependencies. Run `node qa-runtime/browser-e2e.mjs` in an isolated test environment. These tests are not shipped in IPK packages.

The CDP runner allows only the exact loopback fixture origin. Recognized environmental browser injections are blocked before network access; unknown external requests fail the test. Request query strings are redacted in evidence. The network boundary and browser interaction expression tests cover attribution, escaping, visibility, disabled controls and generated JavaScript syntax. A local browser fixture does not establish hardware acceptance.
