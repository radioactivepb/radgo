# Items to verify

At setup, three issues remained open in the v1.3.3 milestone.

- [#801](https://git.radon.win/radon/radgo/issues/801) covers RADV VP9 10-bit interframes.
- [#706](https://git.radon.win/radon/radgo/issues/706) covers system video decoding.
- [#707](https://git.radon.win/radon/radgo/issues/707) covers GPU drawing of decoded frames.

Compare their acceptance criteria with [PR #825](https://git.radon.win/radon/radgo/pulls/825)
and the [hardware test guide](../radlib/video/internal/vkvideo/HARDWARE_TESTS.md)
before classifying them as regressions or closing them.

The mirror job failed on c1450eb. Check Forgejo Actions for the current
result. Preserve the [mirror safeguards](../scripts/mirror-github.sh).
