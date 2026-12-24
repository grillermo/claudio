# frozen_string_literal: true

# Runs offline and anywhere (Linux included): only the pure parts of the Mac release, the
# manifest and the per-target version edits of ios/project.yml.

require "minitest/autorun"
require "json"
require_relative "mac_builder"
require_relative "release"

class MacBuilderTest < Minitest::Test
  YML = File.read(File.join(__dir__, "../../ios/project.yml"))

  def test_manifest_has_version_url_and_hash
    json = MacBuilder.manifest_json(version: "0.2.0", build: "7",
                                    url: "https://files.chiq.me/files/Claudio-mac-0.2.0.zip",
                                    zip_bytes: "hello", notes: ["Palette"])
    m = JSON.parse(json)
    assert_equal "0.2.0", m["version"]
    assert_equal "7", m["build"]
    assert_equal "https://files.chiq.me/files/Claudio-mac-0.2.0.zip", m["url"]
    assert_equal "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824", m["sha256"]
    assert_equal ["Palette"], m["notes"]
  end

  def test_zip_name_carries_the_version
    # A pinned zip name would be served stale by Cloudflare's edge and fail the hash check.
    assert_equal "Claudio-mac-0.2.0.zip", MacBuilder.zip_name("0.2.0")
  end

  def test_manifest_url_for_a_publish_base
    assert_equal "https://files.chiq.me/files/claudio-mac-manifest.json",
                 MacBuilder.manifest_url("https://files.chiq.me")
    assert_equal "http://host:8080/files/claudio-mac-manifest.json", MacBuilder.manifest_url("http://host:8080//")
  end

  # scripts/install-mac reads the built app from this path after build_local.
  def test_archived_app_sits_inside_the_archive
    assert_equal "/w/Claudio-mac.xcarchive/Products/Applications/Claudio.app", MacBuilder.archived_app("/w")
  end

  def test_bumps_the_mac_target_only
    out = MacBuilder.bump_versions(YML, "0.2.0")
    assert_match(/ClaudioMac:.*MARKETING_VERSION: "0.2.0"/m, out)
    assert_equal YML.split("ClaudioMac:").first, out.split("ClaudioMac:").first
    _, mac_build = Release.target_versions(YML, "ClaudioMac")
    assert_equal ["0.2.0", (mac_build.to_i + 1).to_s], Release.target_versions(out, "ClaudioMac")
  end

  def test_reads_each_targets_versions
    ios = Release.target_versions(YML, "ClaudioiOS")
    mac = Release.target_versions(YML, "ClaudioMac")
    ios.each { |v| assert_match(/\A[\d.]+\z/, v) }
    mac.each { |v| assert_match(/\A[\d.]+\z/, v) }
  end

  def test_ios_bump_leaves_the_mac_target_alone
    out = Release.set_target_versions(YML, "ClaudioiOS", version: "9.9.9", build: "999")
    assert_equal ["9.9.9", "999"], Release.target_versions(out, "ClaudioiOS")
    assert_equal Release.target_versions(YML, "ClaudioMac"), Release.target_versions(out, "ClaudioMac")
    assert_equal YML.split("ClaudioMac:").last, out.split("ClaudioMac:").last
  end

  def test_unknown_target_raises
    assert_raises(RuntimeError) { Release.target_versions(YML, "Nope") }
  end

  def test_next_version
    assert_equal "0.1.1", Release.next_version("0.1.0", nil)
    assert_equal "0.1.1", Release.next_version("0.1.0", "patch")
    assert_equal "0.2.0", Release.next_version("0.1.3", "minor")
    assert_equal "1.0.0", Release.next_version("0.1.3", "major")
    assert_equal "2.3.4", Release.next_version("0.1.3", "2.3.4")
    assert_nil Release.next_version("0.1.3", "bogus")
  end

  def test_take_option_pulls_repeatable_flags
    argv = ["minor", "--note", "a", "--summary=Hi", "-n", "b", "--yes"]
    assert_equal %w[a b], Release.take_option(argv, "--note", "-n")
    assert_equal ["Hi"], Release.take_option(argv, "--summary")
    assert_equal %w[minor --yes], argv
  end

  # Over SSH without a UTF-8 locale, ARGV arrives as ASCII-8BIT; a "⌘" in a note then broke
  # clean_notes' UTF-8 regexp.
  def test_take_option_reads_binary_argv_as_utf8
    argv = ["--note", "⌘K palette".b, "--summary=Mac ⌃⌥".b]
    notes = Release.take_option(argv, "--note")
    summary = Release.take_option(argv, "--summary").last
    assert_equal ["⌘K palette"], Release.clean_notes(notes)
    assert_equal "Mac ⌃⌥", summary
    assert_equal Encoding::UTF_8, summary.encoding
  end

  def test_clean_notes_splits_and_strips_bullets
    assert_equal %w[one two three], Release.clean_notes(["- one\n* two", "  • three ", ""])
  end

  def test_release_notes_text
    assert_equal "Hi\n\n• a\n• b", Release.release_notes_text("1.0", summary: "Hi", bullets: %w[a b])
    assert_equal "What's new in 1.0:\n\n• a", Release.release_notes_text("1.0", summary: nil, bullets: ["a"])
    assert_equal "Release 1.0.", Release.release_notes_text("1.0", summary: nil, bullets: [])
  end
end
