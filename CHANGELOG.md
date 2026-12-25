# Changelog

## [0.12.0](https://github.com/maksimyugai/github-runners/compare/v1.11.0...v0.12.0) (2026-12-25)


### Bug Fixes

* fail the runner switch when an installation reaches no repositories ([912da73](https://github.com/maksimyugai/github-runners/commit/912da732612b914540abe68132bd9189ff357731))
* fail the runner switch when an installation reaches no repositories ([654a8bb](https://github.com/maksimyugai/github-runners/commit/654a8bbab2ca2d7f7062ab1852179dcd34803bdc))

## [1.11.0](https://github.com/maksimyugai/github-runners/compare/v1.10.0...v1.11.0) (2026-12-24)


### Features

* add a button that moves all jobs to GitHub-hosted runners ([#106](https://github.com/maksimyugai/github-runners/issues/106)) ([81fdf4a](https://github.com/maksimyugai/github-runners/commit/81fdf4a10f59cd4ba80db04b36912a917ba524c9))


### Bug Fixes

* give the runner service its own Podman socket ([#109](https://github.com/maksimyugai/github-runners/issues/109)) ([13399e1](https://github.com/maksimyugai/github-runners/commit/13399e14722c068874d74a6a4215460d417a9b2f))

## [1.10.0](https://github.com/maksimyugai/github-runners/compare/v1.9.1...v1.10.0) (2026-12-23)


### Features

* cache Rust toolchains and crates in runner volumes ([#101](https://github.com/maksimyugai/github-runners/issues/101)) ([4b7f661](https://github.com/maksimyugai/github-runners/commit/4b7f6612d06707ddb97da7e1a5773ba4378547a8))


### Bug Fixes

* wait for the orchestrator to start before an update after a boot ([#99](https://github.com/maksimyugai/github-runners/issues/99)) ([ca82b7d](https://github.com/maksimyugai/github-runners/commit/ca82b7d3cb5a6d88f27d0b74c368068ed9853f17))

## [1.9.1](https://github.com/maksimyugai/github-runners/compare/v1.9.0...v1.9.1) (2026-12-22)


### Bug Fixes

* keep the GHCR login across reboots and report refused update pulls ([#94](https://github.com/maksimyugai/github-runners/issues/94)) ([4c5305f](https://github.com/maksimyugai/github-runners/commit/4c5305f10f7ab836d3c036a1ea9b6291336f891d))
* report a checkout that cannot fetch the private repository ([#97](https://github.com/maksimyugai/github-runners/issues/97)) ([9a4a811](https://github.com/maksimyugai/github-runners/commit/9a4a8115b7271a05faae7e7cb6e56ff0c95f772a))

## [1.9.0](https://github.com/maksimyugai/github-runners/compare/v1.8.0...v1.9.0) (2026-12-21)


### Features

* add orchestrator status --check for scripts ([#79](https://github.com/maksimyugai/github-runners/issues/79)) ([2ad3a8c](https://github.com/maksimyugai/github-runners/commit/2ad3a8c8e7ff072cc5e19e950a71b45b23546db0))
* compare host and runner DNS on a disposable Podman bridge ([#91](https://github.com/maksimyugai/github-runners/issues/91)) ([a07898b](https://github.com/maksimyugai/github-runners/commit/a07898be0ba4fe6c4dafb0eb09633440d46b04fb))


### Bug Fixes

* give each runner its own network so that peer exits do not cut it off ([#92](https://github.com/maksimyugai/github-runners/issues/92)) ([71f9a3a](https://github.com/maksimyugai/github-runners/commit/71f9a3aee5841715feb6e608514388eb8c0036e5))
* report a changed host failure before full recovery ([#86](https://github.com/maksimyugai/github-runners/issues/86)) ([7ed7c8f](https://github.com/maksimyugai/github-runners/commit/7ed7c8f535bd11ba8ed20fea19021a7df8b541e5))

## [1.8.0](https://github.com/maksimyugai/github-runners/compare/v1.7.1...v1.8.0) (2026-12-20)


### Features

* show memory use in the metrics ([#75](https://github.com/maksimyugai/github-runners/issues/75)) ([e07db37](https://github.com/maksimyugai/github-runners/commit/e07db37bd53a69a6c7c4e247ac913f08ceb5b123))

## [1.7.1](https://github.com/maksimyugai/github-runners/compare/v1.7.0...v1.7.1) (2026-12-20)


### Bug Fixes

* record how long jobs wait ([#72](https://github.com/maksimyugai/github-runners/issues/72)) ([0330c85](https://github.com/maksimyugai/github-runners/commit/0330c8526ec31f6d177f62aa44d194a23cb7aa29))

## [1.7.0](https://github.com/maksimyugai/github-runners/compare/v1.6.0...v1.7.0) (2026-12-20)


### Features

* expose Prometheus metrics ([#69](https://github.com/maksimyugai/github-runners/issues/69)) ([f2bf756](https://github.com/maksimyugai/github-runners/commit/f2bf7567b42487c5f02176296daa2d80498f2a20))

## [1.6.0](https://github.com/maksimyugai/github-runners/compare/v1.5.1...v1.6.0) (2026-12-20)


### Features

* restart the orchestrator when it stops or hangs ([#62](https://github.com/maksimyugai/github-runners/issues/62)) ([9ae2323](https://github.com/maksimyugai/github-runners/commit/9ae2323a1b02635b891a36beccfeb97d92d5987f))
* set up a runner host with one script ([#67](https://github.com/maksimyugai/github-runners/issues/67)) ([4e334d6](https://github.com/maksimyugai/github-runners/commit/4e334d669dd8ce97ee139a44c950b98264e48276))
* switch between a primary and a standby host ([#66](https://github.com/maksimyugai/github-runners/issues/66)) ([721e776](https://github.com/maksimyugai/github-runners/commit/721e77636fd53015e7db12ef6fd04e62b84ea7f3))

## [1.5.1](https://github.com/maksimyugai/github-runners/compare/v1.5.0...v1.5.1) (2026-12-19)


### Bug Fixes

* keep the container monitor alive after an automatic update ([#59](https://github.com/maksimyugai/github-runners/issues/59)) ([90aae33](https://github.com/maksimyugai/github-runners/commit/90aae3359515ee9d850784cd65678990daf6bb8d))

## [1.5.0](https://github.com/maksimyugai/github-runners/compare/v1.4.2...v1.5.0) (2026-12-18)


### Features

* update the host to new releases automatically ([#56](https://github.com/maksimyugai/github-runners/issues/56)) ([e36a6d3](https://github.com/maksimyugai/github-runners/commit/e36a6d3ab8ba9aae6cc4cb46b47af71021a3c7e3))


### Bug Fixes

* leave out the empty table when every scale set is idle ([#53](https://github.com/maksimyugai/github-runners/issues/53)) ([c789d14](https://github.com/maksimyugai/github-runners/commit/c789d141fbc12ac8ab73607b7e1e0653e187e402))

## [1.4.2](https://github.com/maksimyugai/github-runners/compare/v1.4.1...v1.4.2) (2026-12-18)


### Bug Fixes

* show scale sets as connected once their session opens ([#50](https://github.com/maksimyugai/github-runners/issues/50)) ([2bf851b](https://github.com/maksimyugai/github-runners/commit/2bf851b400c9de05f478951d66bdd343449ea6d3))

## [1.4.1](https://github.com/maksimyugai/github-runners/compare/v1.4.0...v1.4.1) (2026-12-18)


### Features

* add a status command ([#47](https://github.com/maksimyugai/github-runners/issues/47)) ([1986c82](https://github.com/maksimyugai/github-runners/commit/1986c825d2aa412aaa8d1fcc9ec7f07e8ff96b0a))

## [1.4.0](https://github.com/maksimyugai/github-runners/compare/v1.3.0...v1.4.0) (2026-12-17)


### Features

* keep runners from reaching the local network ([#45](https://github.com/maksimyugai/github-runners/issues/45)) ([165b52a](https://github.com/maksimyugai/github-runners/commit/165b52a5ae476fda48ca63f06a66a8c28abb26b5))

## [1.3.0](https://github.com/maksimyugai/github-runners/compare/v1.2.0...v1.3.0) (2026-12-17)


### Features

* send alerts to Telegram ([#44](https://github.com/maksimyugai/github-runners/issues/44)) ([c948098](https://github.com/maksimyugai/github-runners/commit/c9480984f1672877a783dd5ecfe3d082ae4aeff0))


### Bug Fixes

* keep image names from other repositories during cleanup ([#42](https://github.com/maksimyugai/github-runners/issues/42)) ([5064f52](https://github.com/maksimyugai/github-runners/commit/5064f52086e82f2e0a114990b47da207ba556f75))

## [1.2.0](https://github.com/maksimyugai/github-runners/compare/v1.1.1...v1.2.0) (2026-12-17)


### Features

* clean up caches and old images every night ([#39](https://github.com/maksimyugai/github-runners/issues/39)) ([20a61d1](https://github.com/maksimyugai/github-runners/commit/20a61d11e1bbe9e5e86b5b26e3f6312f8ecaf35b))

## [1.1.1](https://github.com/maksimyugai/github-runners/compare/v1.1.0...v1.1.1) (2026-12-17)


### Bug Fixes

* bump library/ubuntu from 24.04 to 26.04 in /docker/runner-base ([#36](https://github.com/maksimyugai/github-runners/issues/36)) ([0a38396](https://github.com/maksimyugai/github-runners/commit/0a3839694f1a9208d8c1720fb77c980689fa08fe))

## [1.1.0](https://github.com/maksimyugai/github-runners/compare/v1.0.1...v1.1.0) (2026-12-17)


### Features

* limit the memory, CPU, and lifetime of runners ([#33](https://github.com/maksimyugai/github-runners/issues/33)) ([d04a18d](https://github.com/maksimyugai/github-runners/commit/d04a18da14b657f0bc122cf64af886d4abe7fae6))

## [1.0.1](https://github.com/maksimyugai/github-runners/compare/v1.0.0...v1.0.1) (2026-12-17)


### Bug Fixes

* give the deploy tier its own cache volumes ([#30](https://github.com/maksimyugai/github-runners/issues/30)) ([4f75001](https://github.com/maksimyugai/github-runners/commit/4f75001d492b1b5f0e012271aaa3c5dfc5f58ca5))
* update Go to 1.27.5 and check dependencies automatically ([#31](https://github.com/maksimyugai/github-runners/issues/31)) ([4ce9aac](https://github.com/maksimyugai/github-runners/commit/4ce9aaca3daa3c224e0f1b87d51b018fd49601fc))

## [1.0.0](https://github.com/maksimyugai/github-runners/compare/v0.4.0...v1.0.0) (2026-12-16)


### ⚠ BREAKING CHANGES

* remove the webhook orchestrator and the Cloudflare Tunnel ([#21](https://github.com/maksimyugai/github-runners/issues/21))

### Features

* remove the webhook orchestrator and the Cloudflare Tunnel ([#21](https://github.com/maksimyugai/github-runners/issues/21)) ([2856c46](https://github.com/maksimyugai/github-runners/commit/2856c468bc0979340f6e6161124cc8b5ebe7b974))

## [0.4.0](https://github.com/maksimyugai/github-runners/compare/v0.3.0...v0.4.0) (2026-12-16)


### Features

* add a Go orchestrator based on runner scale sets ([#17](https://github.com/maksimyugai/github-runners/issues/17)) ([26a0a1e](https://github.com/maksimyugai/github-runners/commit/26a0a1ee20e360e1faab4c744b46e7ff403d2f7f))
* let the orchestrator skip migrated repositories ([#15](https://github.com/maksimyugai/github-runners/issues/15)) ([26657bf](https://github.com/maksimyugai/github-runners/commit/26657bf95a5ebfdc0dba52c10315809eaf20bc78))

## [0.3.0](https://github.com/maksimyugai/github-runners/compare/v0.2.0...v0.3.0) (2026-12-16)


### Features

* cache system packages and tools for runner jobs ([#10](https://github.com/maksimyugai/github-runners/issues/10)) ([9883c4f](https://github.com/maksimyugai/github-runners/commit/9883c4f29ba1d9fc3bc4d8b6002b7bf93866dbc5))

## [0.2.0](https://github.com/maksimyugai/github-runners/compare/v0.1.1...v0.2.0) (2026-12-14)


### Features

* add runner version update script ([d3c1173](https://github.com/maksimyugai/github-runners/commit/d3c117343d75d4e423ba5da95c765eeadb33e8bc))
* add runner version update script ([2215c06](https://github.com/maksimyugai/github-runners/commit/2215c0625f2eaf1813116e8d50247e4fbf647382))

## [0.1.1](https://github.com/maksimyugai/github-runners/compare/v0.1.0...v0.1.1) (2026-08-22)


### Bug Fixes

* accept GitHub App's PKCS[#1](https://github.com/maksimyugai/github-runners/issues/1) private key, not just PKCS[#8](https://github.com/maksimyugai/github-runners/issues/8) ([07d668f](https://github.com/maksimyugai/github-runners/commit/07d668f546e7383cfe822ac752611454e2907121))
* re-chown cache volume mounts at container start ([b2589b5](https://github.com/maksimyugai/github-runners/commit/b2589b58a23bbc9a1eae9a7c66b1696eb312f93c))
