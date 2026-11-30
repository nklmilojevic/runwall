{
  description = "Runwall: a live wall of GitHub Actions runs and keyboard-driven PR TUI";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs =
    { self, nixpkgs }:
    let
      systems = [
        "aarch64-darwin"
        "x86_64-darwin"
        "aarch64-linux"
        "x86_64-linux"
      ];
      forAllSystems =
        f:
        nixpkgs.lib.genAttrs systems (
          system:
          f (
            import nixpkgs {
              inherit system;
              # The 1Password CLI is unfree; nothing else is.
              config.allowUnfreePredicate = pkg: nixpkgs.lib.getName pkg == "1password-cli";
            }
          )
        );
      version = self.shortRev or self.dirtyShortRev or "dev";
      vendorHash = "sha256-rJzuSUcdQGOPfdksbzrDqY1uaUdt0qhCZ1KgbeJHm/E=";
      mkPackages =
        pkgs:
        let
          buildGoModule = pkgs.buildGoModule.override { go = pkgs.go_1_26; };
          commonMeta = with pkgs.lib; {
            homepage = "https://github.com/nklmilojevic/runwall";
            license = licenses.agpl3Only;
            platforms = platforms.unix;
          };
        in
        {
          runwall = buildGoModule {
            pname = "runwall";
            inherit version vendorHash;
            src = self;
            subPackages = [ "cmd/runwall" ];
            env.CGO_ENABLED = 0;
            ldflags = [
              "-s"
              "-w"
              "-X main.version=${version}"
            ];
            meta = commonMeta // {
              description = "Live dashboard for GitHub Actions runs and pull requests";
              mainProgram = "runwall";
            };
          };

          runwall-cli = buildGoModule {
            pname = "runwall-cli";
            inherit version vendorHash;
            src = self;
            subPackages = [ "cmd/runwall-cli" ];
            nativeBuildInputs = [ pkgs.installShellFiles ];
            env.CGO_ENABLED = 0;
            ldflags = [
              "-s"
              "-w"
              "-X main.version=${version}"
            ];
            postInstall = pkgs.lib.optionalString (pkgs.stdenv.buildPlatform.canExecute pkgs.stdenv.hostPlatform) ''
              installShellCompletion --cmd runwall-cli \
                --bash <($out/bin/runwall-cli completion bash) \
                --fish <($out/bin/runwall-cli completion fish) \
                --zsh <($out/bin/runwall-cli completion zsh)
            '';
            meta = commonMeta // {
              description = "Keyboard-driven TUI for GitHub pull requests and Actions runs";
              mainProgram = "runwall-cli";
            };
          };
        };
    in
    {
      packages = forAllSystems (
        pkgs:
        let
          ps = mkPackages pkgs;
        in
        ps
        // {
          default = ps.runwall-cli;
        }
      );

      apps = forAllSystems (pkgs: {
        runwall = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.runwall}/bin/runwall";
        };
        runwall-cli = {
          type = "app";
          program = "${self.packages.${pkgs.stdenv.hostPlatform.system}.runwall-cli}/bin/runwall-cli";
        };
        default = self.apps.${pkgs.stdenv.hostPlatform.system}.runwall-cli;
      });

      overlays.default = final: _prev: mkPackages final;

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages =
            with pkgs;
            [
              go_1_26
              gopls
              golangci-lint
              just
              lefthook
              oxfmt
              zizmor
              sqlite
              _1password-cli
              cloudflared
              kubectl
              kustomize
            ]
            ++ lib.optionals stdenv.hostPlatform.isDarwin [ terminal-notifier ];

          # templ comes from go.mod (`go tool templ`) so local builds and CI use the same version.
          shellHook = ''
            export GOTOOLCHAIN=local
            # Install the git hooks from .lefthook.toml (formatting, zizmor, checks before push).
            if [ -d .git ]; then lefthook install >/dev/null; fi
          '';
        };
      });

      formatter = forAllSystems (pkgs: pkgs.nixfmt-rfc-style);
    };
}
