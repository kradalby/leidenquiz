{
  description = "Leiden Pub Quiz: public site rendered in Go, tailnet-only admin";

  # Inputs are tack pins (.tack/pins.toml); `tack update` moves them. These
  # placeholders let a plain flake `follows` them (manic-systems/tack#260).
  inputs = {
    empty = {
      url = "file+https://raw.githubusercontent.com/NixOS/nixpkgs/619c39f6eac5d1ed6b8f073a9414baf7034b2356/nixos/tests/empty-file";
      flake = false;
    };
    nixpkgs.follows = "empty";
    go.follows = "empty";
    flake-utils.follows = "empty";
  };

  outputs =
    { ... }@args:
    let
      inputs = (import ./.tack) {
        overrides = args.tackOverrides or { };
        flakeInputs = args;
      };
      inherit (inputs) nixpkgs flake-utils;
      kn = inputs.kranix.lib;
      callApp = pkgs: kn.callGoApp pkgs inputs.go ./package.nix { };
    in
    {
      overlays.default = final: _: { leidenquiz = callApp final; };
    }
    # eachDefaultSystem still lists x86_64-darwin, which nixpkgs dropped.
    // flake-utils.lib.eachSystem [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ] (
      system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
        leidenquiz = callApp pkgs;
        inherit (leidenquiz) withStatic;
        common = {
          inherit pkgs;
          root = ./.;
          pname = "leidenquiz";
          inherit (leidenquiz) vendorHash;
          goSource = inputs.go;
          package = leidenquiz;
          extraSrc = [ ./db/schema.sql ];
          embedDirs = [ ./static/files ];
          prettier = true;
          fmtExts = [ "sh" ];
          treefmtExtra = {
            programs.shfmt.enable = true;
            settings.formatter.shfmt.options = [
              "-i"
              "2"
              "-ci"
            ];
            # prettier walks past the repo root for an .editorconfig; a
            # developer's would restyle what the sandboxed check sees.
            settings.formatter.prettier.options = [ "--no-editorconfig" ];
            # Golden files are byte-exact renderer output, htmx is the
            # pinned release (checks.htmx-vendored), dbsqlc is sqlc's.
            settings.global.excludes = [
              "**/testdata/**"
              "static/files/htmx.min.js"
              "db/dbsqlc/**"
              ".tack/**"
            ];
          };
        };
        tools = kn.goDevTools common;

        # The vendored htmx must be exactly the pinned release.
        htmx = pkgs.fetchurl {
          url = "https://unpkg.com/htmx.org@4.0.0/dist/htmx.min.js";
          hash = "sha256-5ITZFxqdswo5yPFuPXCdQTfzIRxln45hJYFmNQM9WT8=";
        };
      in
      {
        packages.default = leidenquiz;
        formatter = kn.formatter common;

        checks = {
          build = leidenquiz;
          # The build tests only cmd/leidenquiz; this is the whole-module gate.
          gotest = withStatic (
            kn.goTest (
              common
              // {
                goRace = true;
                testFlags = [ "-shuffle=on" ];
              }
            )
          );
          golangci-lint = withStatic (kn.goLint common);
          formatting = kn.goFormat common;
          sqlc = kn.goGenerate (
            common
            // {
              extraSrc = common.extraSrc ++ [
                ./sqlc.yaml
                ./db/queries
              ];
              generateCommand = "sqlc generate";
              # sqlc never deletes a file whose query file is gone.
              preGen = ''
                export PATH=${pkgs.sqlc}/bin:$PATH
                rm -f db/dbsqlc/*.go
              '';
            }
          );
          htmx-vendored = pkgs.runCommand "leidenquiz-htmx-vendored" { } ''
            cmp ${htmx} ${./static/files/htmx.min.js}
            touch $out
          '';
        };

        devShells.default = pkgs.mkShell {
          packages = [
            tools.go
            tools.gopls
            tools.golangci-lint
            tools.gofumpt
            tools.gotools
            tools.govulncheck
            (kn.formatter common)
            pkgs.sqlc
            pkgs.prek
            pkgs.tailwindcss_4
            leidenquiz.fonttools
          ];
          LEIDENQUIZ_FONTS = leidenquiz.fonts;
          shellHook = ''
            # A go.mod ahead of the pinned Go must fail loudly, not download.
            export GOTOOLCHAIN=local
          '';
        };

        apps =
          let
            app =
              drv: description:
              flake-utils.lib.mkApp { inherit drv; }
              // {
                meta = { inherit description; };
              };
          in
          {
            default = app leidenquiz "Run the Leiden Pub Quiz server";
          };
      }
    );
}
