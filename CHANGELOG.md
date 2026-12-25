# Changelog

## [2.0.0](https://github.com/maksimyugai/github-runners/compare/v1.11.0...v2.0.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* remove the webhook orchestrator and the Cloudflare Tunnel ([#21](https://github.com/maksimyugai/github-runners/issues/21))

### Features

* add a button that moves all jobs to GitHub-hosted runners ([#106](https://github.com/maksimyugai/github-runners/issues/106)) ([c503764](https://github.com/maksimyugai/github-runners/commit/c50376438cdc6157e17a7ccadd467ac17f4d8e2e))
* add a Go orchestrator based on runner scale sets ([#17](https://github.com/maksimyugai/github-runners/issues/17)) ([5adf121](https://github.com/maksimyugai/github-runners/commit/5adf121e831a3293fcd1d6f9f5807e2317a2da81))
* add a status command ([#47](https://github.com/maksimyugai/github-runners/issues/47)) ([6e327d8](https://github.com/maksimyugai/github-runners/commit/6e327d834ef034a3b56bbe8a6f58d9f16f78d8c3))
* add orchestrator status --check for scripts ([#79](https://github.com/maksimyugai/github-runners/issues/79)) ([9141264](https://github.com/maksimyugai/github-runners/commit/9141264034e57866b300dbb2e6c9b747a00d78ad))
* add runner version update script ([13b2e23](https://github.com/maksimyugai/github-runners/commit/13b2e237a32e36746dbd1d567538644b8676c231))
* add runner version update script ([7eb4390](https://github.com/maksimyugai/github-runners/commit/7eb4390617a81118395afa9e8f858c97ec9a065e))
* cache Rust toolchains and crates in runner volumes ([#101](https://github.com/maksimyugai/github-runners/issues/101)) ([7a22a44](https://github.com/maksimyugai/github-runners/commit/7a22a441b84d6bb2c9ff8091aa8da03cecb79b77))
* cache system packages and tools for runner jobs ([#10](https://github.com/maksimyugai/github-runners/issues/10)) ([0834534](https://github.com/maksimyugai/github-runners/commit/08345343b94e3f778bcbcbe51950ba6a1a8be846))
* clean up caches and old images every night ([#39](https://github.com/maksimyugai/github-runners/issues/39)) ([5a6ff1e](https://github.com/maksimyugai/github-runners/commit/5a6ff1e94c20ffb7ef6e02318f43904ec2d80fc0))
* compare host and runner DNS on a disposable Podman bridge ([#91](https://github.com/maksimyugai/github-runners/issues/91)) ([72e995d](https://github.com/maksimyugai/github-runners/commit/72e995d8b2e8567464179bcd87d35916c66a7cd9))
* expose Prometheus metrics ([#69](https://github.com/maksimyugai/github-runners/issues/69)) ([364b1a9](https://github.com/maksimyugai/github-runners/commit/364b1a921e618551dd0f4f751de1f949440195db))
* keep runners from reaching the local network ([#45](https://github.com/maksimyugai/github-runners/issues/45)) ([bbbc32b](https://github.com/maksimyugai/github-runners/commit/bbbc32bc55545b27349904b50ed09ff5b8855912))
* let the orchestrator skip migrated repositories ([#15](https://github.com/maksimyugai/github-runners/issues/15)) ([09621f0](https://github.com/maksimyugai/github-runners/commit/09621f0827832bb0dfc9229f63a0d51edb218280))
* limit the memory, CPU, and lifetime of runners ([#33](https://github.com/maksimyugai/github-runners/issues/33)) ([c218d6f](https://github.com/maksimyugai/github-runners/commit/c218d6f362658b640b03ef7e3eacdce8f0444561))
* remove the webhook orchestrator and the Cloudflare Tunnel ([#21](https://github.com/maksimyugai/github-runners/issues/21)) ([6da3d3a](https://github.com/maksimyugai/github-runners/commit/6da3d3a652ee222795fe46a1549bc3a967b4eb82))
* restart the orchestrator when it stops or hangs ([#62](https://github.com/maksimyugai/github-runners/issues/62)) ([9936fd7](https://github.com/maksimyugai/github-runners/commit/9936fd7ef0db18c9678e713be92ff5b84b48f5e9))
* send alerts to Telegram ([#44](https://github.com/maksimyugai/github-runners/issues/44)) ([9cc0839](https://github.com/maksimyugai/github-runners/commit/9cc0839a817796d2025c206411e477daafad8c6b))
* set up a runner host with one script ([#67](https://github.com/maksimyugai/github-runners/issues/67)) ([981cc6b](https://github.com/maksimyugai/github-runners/commit/981cc6bcd11042869e4248180b5480bce27e679d))
* show memory use in the metrics ([#75](https://github.com/maksimyugai/github-runners/issues/75)) ([39248d1](https://github.com/maksimyugai/github-runners/commit/39248d1f1c73586159062ac8851d67c2a2d69c9a))
* switch between a primary and a standby host ([#66](https://github.com/maksimyugai/github-runners/issues/66)) ([da42e28](https://github.com/maksimyugai/github-runners/commit/da42e2870fbd102e1f0ad1334a09a3cdc089df7b))
* update the host to new releases automatically ([#56](https://github.com/maksimyugai/github-runners/issues/56)) ([0c3d48e](https://github.com/maksimyugai/github-runners/commit/0c3d48ecb6f2ce8eee5ced5aa45bce288f844f35))


### Bug Fixes

* accept GitHub App's PKCS[#1](https://github.com/maksimyugai/github-runners/issues/1) private key, not just PKCS[#8](https://github.com/maksimyugai/github-runners/issues/8) ([7ba044c](https://github.com/maksimyugai/github-runners/commit/7ba044c29e470f4c50b00aee27b03eb8692fa560))
* bump library/ubuntu from 24.04 to 26.04 in /docker/runner-base ([#36](https://github.com/maksimyugai/github-runners/issues/36)) ([1d4490a](https://github.com/maksimyugai/github-runners/commit/1d4490a3b338c87058007916f388d7ea1eb89f41))
* give each runner its own network so that peer exits do not cut it off ([#92](https://github.com/maksimyugai/github-runners/issues/92)) ([0b2919a](https://github.com/maksimyugai/github-runners/commit/0b2919aaa47dfc56a8d7bc0af99fa490869fa8ad))
* give the deploy tier its own cache volumes ([#30](https://github.com/maksimyugai/github-runners/issues/30)) ([cc41b57](https://github.com/maksimyugai/github-runners/commit/cc41b5751117031c0fae288fe361dfd3db412d4c))
* give the runner service its own Podman socket ([#109](https://github.com/maksimyugai/github-runners/issues/109)) ([2dddd66](https://github.com/maksimyugai/github-runners/commit/2dddd668091a5177f182d1faf06f5321ca6b4d78))
* keep image names from other repositories during cleanup ([#42](https://github.com/maksimyugai/github-runners/issues/42)) ([89892c2](https://github.com/maksimyugai/github-runners/commit/89892c26ea5ff53c2684ead98860d37ee159e3b5))
* keep the container monitor alive after an automatic update ([#59](https://github.com/maksimyugai/github-runners/issues/59)) ([8844ae4](https://github.com/maksimyugai/github-runners/commit/8844ae4eadb593cabf00a036d3cc79eeecc04e98))
* keep the GHCR login across reboots and report refused update pulls ([#94](https://github.com/maksimyugai/github-runners/issues/94)) ([b23e358](https://github.com/maksimyugai/github-runners/commit/b23e358ba026a20722441a302a69d64e9427c06f))
* leave out the empty table when every scale set is idle ([#53](https://github.com/maksimyugai/github-runners/issues/53)) ([481e3be](https://github.com/maksimyugai/github-runners/commit/481e3be6b4728f4e53366cef68aaa100598e8e7b))
* re-chown cache volume mounts at container start ([d8dd3e2](https://github.com/maksimyugai/github-runners/commit/d8dd3e2b53d701809524eabb096746e0754a6f6b))
* record how long jobs wait ([#72](https://github.com/maksimyugai/github-runners/issues/72)) ([0217808](https://github.com/maksimyugai/github-runners/commit/02178089b3af9092e558344a6cbf2f9f7b8fac94))
* report a changed host failure before full recovery ([#86](https://github.com/maksimyugai/github-runners/issues/86)) ([97b2f73](https://github.com/maksimyugai/github-runners/commit/97b2f73456cf2925cde3e8b6d5f6c537383ceafb))
* report a checkout that cannot fetch the private repository ([#97](https://github.com/maksimyugai/github-runners/issues/97)) ([afb0a37](https://github.com/maksimyugai/github-runners/commit/afb0a373febe4d139625042f14f6f57e64719f25))
* show scale sets as connected once their session opens ([#50](https://github.com/maksimyugai/github-runners/issues/50)) ([7aa7d3b](https://github.com/maksimyugai/github-runners/commit/7aa7d3b7beaff6429917ba8cf978b0c3b0889469))
* update Go to 1.27.5 and check dependencies automatically ([#31](https://github.com/maksimyugai/github-runners/issues/31)) ([3f60b56](https://github.com/maksimyugai/github-runners/commit/3f60b56af87e8d43214ff24a02158c4f06bbd16f))
* verify runner images before and after host updates ([#57](https://github.com/maksimyugai/github-runners/issues/57)) ([035d2cb](https://github.com/maksimyugai/github-runners/commit/035d2cbd4480ea1f484d47a6fcd0ea237e8210cf))
* wait for the orchestrator to start before an update after a boot ([#99](https://github.com/maksimyugai/github-runners/issues/99)) ([2dbb0b4](https://github.com/maksimyugai/github-runners/commit/2dbb0b48fabe6bb17f2f4b3aff2b1df5ce6b25a6))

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
