# callPackage-style, so `.override { buildGoModule = …; }` swaps the Go.
{
  lib,
  buildGoModule,
  runCommand,
  tailwindcss_4,
  python3,
  fetchurl,
  linkFarm,
}:
let
  fs = lib.fileset;

  fonttools = python3.withPackages (p: [
    p.fonttools
    p.brotli
  ]);

  # The variable TTFs and their licences from google/fonts, one file each:
  # nixpkgs' google-fonts fetches the whole 3 GB repository to pick four.
  # build.sh subsets the ones the CSS names to WOFF2 and ships the licences
  # beside them (OFL condition 2).
  fontsRev = "5bb28733cec313b63fbd415b574b5ae35c8aa8b8";
  font = path: name: hash: {
    inherit name;
    path = fetchurl {
      url = "https://raw.githubusercontent.com/google/fonts/${fontsRev}/ofl/${path}";
      inherit name hash;
    };
  };
  fonts = linkFarm "leidenquiz-fonts" [
    (font "fraunces/Fraunces%5BSOFT%2CWONK%2Copsz%2Cwght%5D.ttf" "Fraunces.ttf"
      "sha256-F3/2wPFOVVCjxiQkfNEYlhHU62XQALFJRMY9lnlYq7s="
    )
    (font "fraunces/Fraunces-Italic%5BSOFT%2CWONK%2Copsz%2Cwght%5D.ttf" "Fraunces-Italic.ttf"
      "sha256-skRIxDcC+sTuhWeB1GGg37qNjllLbo4ZAjS3X+0sDgE="
    )
    (font "inter/Inter%5Bopsz%2Cwght%5D.ttf" "Inter.ttf"
      "sha256-KRYKgP9J3cqyyXcRJH4IsfqyekhKMpzouBPYINxVkDE="
    )
    (font "caveat/Caveat%5Bwght%5D.ttf" "Caveat.ttf"
      "sha256-C9trZgSC0xUxs5RYSfulkWs++GldpwJKnmue48QVeYg="
    )
    (font "fraunces/OFL.txt" "Fraunces-OFL.txt" "sha256-vfTCKALq+AT5mBlYcca4k4qsKsFLLXiovWam8eztgzs=")
    (font "inter/OFL.txt" "Inter-OFL.txt" "sha256-W5MhpCmM/razQ1QWShw6/D2xFFaZhMUCubNdmI/VjFc=")
    (font "caveat/OFL.txt" "Caveat-OFL.txt" "sha256-H52B0JQnPYLziYoe6LWYpxfQUOy/X/e+3hBbcEiAFXs=")
  ];

  # static/dist is built here and copied in before go:embed sees it, for the
  # binary and its tests. Locally `go generate ./static` runs the same build.sh.
  staticDist =
    runCommand "leidenquiz-static"
      {
        src = fs.toSource {
          root = ./.;
          fileset = fs.unions [
            ./static/build.sh
            ./static/input.css
            # Tailwind scans these for class names (input.css @source).
            (fs.fileFilter (f: f.hasExt "go") ./ui)
          ];
        };
        nativeBuildInputs = [
          tailwindcss_4
          fonttools
        ];
        LEIDENQUIZ_FONTS = fonts;
      }
      ''
        cp -r $src/. . && chmod -R u+w .
        cd static
        bash build.sh $out
      '';

  goBuild = buildGoModule (finalAttrs: {
    pname = "leidenquiz";
    version = "0-unstable-2026-12-01";
    src = fs.toSource {
      root = ./.;
      fileset = fs.unions [
        ./go.mod
        ./go.sum
        (fs.fileFilter (f: f.hasExt "go") ./.)
        ./db/schema.sql
        ./admin/upload-prompt.txt
        ./static/files
      ];
    };
    vendorHash = "sha256-2s8tu8uu4vB+TQk/WnzTWugXHPJaGqlAAfa3FQQB+MM=";
    env.CGO_ENABLED = "0";
    subPackages = [ "cmd/leidenquiz" ];
    ldflags = [
      "-s"
      "-X main.version=${finalAttrs.version}"
    ];
    meta = {
      description = "Leiden Pub Quiz website";
      homepage = "https://github.com/kradalby/leidenquiz";
      mainProgram = "leidenquiz";
    };
  });

  withStatic =
    drv:
    drv.overrideAttrs (old: {
      postPatch = (old.postPatch or "") + ''
        mkdir -p static/dist
        cp -r ${staticDist}/. static/dist/
        chmod -R u+w static/dist
      '';
    });
in
(withStatic goBuild).overrideAttrs (old: {
  passthru = (old.passthru or { }) // {
    inherit
      fonts
      fonttools
      staticDist
      withStatic
      ;
  };
})
