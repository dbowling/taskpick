
---

### Install or update

```sh
taskpick --self-update          # from an earlier release
```

or download an archive below and put `taskpick` on your `PATH`.

### Verify this release

The release is immutable, and every archive is covered by a build-provenance attestation signed by the release workflow. With the [GitHub CLI](https://cli.github.com):

```sh
gh release verify {{TAG}} -R {{REPO}}
gh release verify-asset {{TAG}} taskpick_{{VERSION}}_linux_amd64.tar.gz -R {{REPO}}
gh attestation verify taskpick_{{VERSION}}_linux_amd64.tar.gz -R {{REPO}} \
  --signer-workflow {{REPO}}/.github/workflows/release.yml
```

The archives are reproducible: building this tag again gives the same bytes. See [RELEASING.md](https://github.com/{{REPO}}/blob/{{TAG}}/RELEASING.md#verifying-a-release).
