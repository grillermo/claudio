# frozen_string_literal: true

# mac_builder.rb
#
# Builds Claudio for Mac for ../../deploy-mac: bumps the ClaudioMac target in ios/project.yml,
# runs xcodegen, archives the ClaudioMac scheme signed with the team's Apple Development
# certificate (hardened runtime, not notarized), zips the .app with ditto and writes the JSON
# manifest the app's update banner reads (ClaudioCore's MacUpdateManifest). ../install-mac
# uses the same archive step (build_local) to build and install the checkout on any Mac.
#
# A Development-signed, un-notarized app runs on any Mac as long as it arrives without the
# quarantine flag: curl (scripts/install-mac --download) and the in-app updater (URLSession) don't set it.
# A zip downloaded in a browser does, and Gatekeeper then refuses to open it.
#
# Plain Ruby 2.6 (the macmini's system Ruby): no endless defs, no pattern matching.

require "digest"
require "fileutils"
require "json"
require "shellwords"

require_relative "ipa_builder"
require_relative "release"

module MacBuilder
  module_function

  TARGET = "ClaudioMac"
  SCHEME = "ClaudioMac"
  APP_NAME = IpaBuilder::APP_NAME
  # The pinned name the app's ClaudioMacManifestURL points at.
  MANIFEST_NAME = "claudio-mac-manifest.json"
  TAG_PREFIX = "claudio-mac-v"

  # Versioned, like the .ipa: Cloudflare's edge caches zips for hours and ignores
  # Cache-Control, so a pinned name would serve the previous release and fail the hash check.
  def zip_name(version)
    "#{APP_NAME}-mac-#{version}.zip"
  end

  def manifest_json(version:, build:, url:, zip_bytes:, notes:)
    JSON.pretty_generate("version" => version, "build" => build, "url" => url,
                         "sha256" => Digest::SHA256.hexdigest(zip_bytes), "notes" => notes)
  end

  # Sets MARKETING_VERSION and bumps CURRENT_PROJECT_VERSION inside the ClaudioMac target only.
  def bump_versions(yml, version)
    _, build = Release.target_versions(yml, TARGET)
    Release.set_target_versions(yml, TARGET, version: version, build: (build.to_i + 1).to_s)
  end

  # Where the manifest lives for a publish base such as https://files.chiq.me.
  def manifest_url(base)
    "#{base.sub(%r{/+\z}, '')}/files/#{MANIFEST_NAME}"
  end

  # Where `archive` leaves the app inside `out_dir`.
  def archived_app(out_dir)
    File.join(out_dir, "#{APP_NAME}-mac.xcarchive", "Products", "Applications", "#{APP_NAME}.app")
  end

  # Archives ClaudioMac into `out_dir` and returns the path of the signed app (archived_app).
  # `manifest_url` goes in as a command-line build setting (an xcconfig reads the `//` in a
  # URL as a comment), which Info.plist expands into ClaudioMacManifestURL.
  def archive(manifest_url:, out_dir:)
    b = IpaBuilder
    ios = File.join(b::REPO_ROOT, "ios")

    b.step "Generating Xcode project (xcodegen)"
    b.run("#{Shellwords.escape(b.resolve_xcodegen)} -q", chdir: ios)

    ENV["DEVELOPER_DIR"] = b.resolve_developer_dir
    puts "    DEVELOPER_DIR=#{ENV['DEVELOPER_DIR']}"

    archive = File.join(out_dir, "#{APP_NAME}-mac.xcarchive")
    signing = b.unsigned? ? "CODE_SIGNING_ALLOWED=NO " : "DEVELOPMENT_TEAM=#{Shellwords.escape(b.team_id)} "

    b.step "Archiving #{SCHEME} (xcodebuild)#{b.unsigned? ? ' [UNSIGNED]' : ''}"
    b.run(
      "xcodebuild " \
      "-project Claudio.xcodeproj " \
      "-scheme #{SCHEME} " \
      "-configuration Release " \
      "-destination 'generic/platform=macOS' " \
      "-archivePath #{Shellwords.escape(archive)} " \
      "#{signing}" \
      "CLAUDIO_MAC_MANIFEST_URL=#{Shellwords.escape(manifest_url)} " \
      "-allowProvisioningUpdates " \
      "archive",
      chdir: ios
    )

    app = archived_app(out_dir)
    b.die("no #{APP_NAME}.app inside the archive: #{app}") unless Dir.exist?(app)
    b.run("codesign --verify --deep --strict #{Shellwords.escape(app)}", chdir: out_dir) unless b.unsigned?
    puts b.green("    Built: #{app}")
    app
  end

  # Archives ClaudioMac into `out_dir` and zips the app there, for ./deploy-mac. Returns
  # [app, zip].
  def build(manifest_url:, out_dir:, zip_name:)
    b = IpaBuilder
    app = archive(manifest_url: manifest_url, out_dir: out_dir)

    b.step "Zipping (ditto)"
    zip = File.join(out_dir, zip_name)
    # ditto keeps the bundle's symlinks and extended attributes, which a plain zip can mangle
    # and the code signature depends on.
    b.run("/usr/bin/ditto -c -k --keepParent #{Shellwords.escape(app)} #{Shellwords.escape(zip)}", chdir: out_dir)
    [app, zip]
  end

  # scripts/install-mac's default mode: builds the checkout as it is (no version bump, no
  # zip, nothing published) with the same signing as ./deploy-mac, and leaves the app at
  # archived_app(out_dir). The manifest URL is the published one, so the update banner of a
  # local build still offers newer releases.
  def build_local(out_dir)
    b = IpaBuilder
    Release.load_dotenv(File.join(b::REPO_ROOT, ".env"))
    b.die("building Claudio for Mac needs Xcode; run it on a Mac") unless RUBY_PLATFORM.include?("darwin")
    b.ensure_codesign_can_sign! # unlocks the keychain now, not after a long compile
    base = b.env("UPLOAD_BASE") || "https://files.chiq.me"
    archive(manifest_url: manifest_url(base), out_dir: out_dir)
  end

  # Replaces /Applications/Claudio.app with `app` and opens it. scripts/install-mac --app does
  # the work (quit the running copy, look at and set aside the old bundle, move the new one
  # in, open it), so ./deploy-mac and install-mac swap the bundle the same way.
  def install_locally(app)
    b = IpaBuilder
    b.step "Installing into /Applications"
    b.run("#{Shellwords.escape(File.join(b::REPO_ROOT, 'scripts', 'install-mac'))} --app #{Shellwords.escape(app)}",
          chdir: b::REPO_ROOT)
  end
end
