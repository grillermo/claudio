# frozen_string_literal: true

# release.rb
#
# The release plumbing ../../deploy (iOS) and ../../deploy-mac share: .env loading, option
# parsing, version arithmetic, per-target version edits of ios/project.yml, release notes and
# the push. Kept free of Xcode so its tests run anywhere.
#
# Plain Ruby 2.6 (the macmini's system Ruby): no endless defs, no pattern matching.

require "json"
require "shellwords"

require_relative "ipa_builder"

module Release
  module_function

  # Minimal dotenv: load KEY=VALUE lines from .env without overriding a variable already
  # exported in the shell.
  def load_dotenv(path)
    return unless File.exist?(path)

    File.readlines(path).each do |line|
      line = line.strip
      next if line.empty? || line.start_with?("#")

      key, value = line.split("=", 2)
      next unless key && value

      ENV[key] ||= value.strip.gsub(/\A["']|["']\z/, "")
    end
  end

  # Repeatable "--flag value" / "--flag=value" options, pulled out of argv so the version
  # argument stays positional wherever it sits.
  # Values come back as UTF-8: over SSH without a UTF-8 locale ARGV is ASCII-8BIT, and a "⌘"
  # in a note would then break the UTF-8 regexps that clean them.
  def take_option(argv, *names)
    values = []
    i = 0
    while i < argv.length
      arg = argv[i]
      if names.include?(arg)
        value = argv[i + 1]
        IpaBuilder.die("#{arg} needs a value") if value.nil? || value.start_with?("--")
        values << utf8(value)
        argv.slice!(i, 2)
      elsif (eq = utf8(arg).match(/\A(--[a-z-]+)=(.*)\z/m)) && names.include?(eq[1])
        values << eq[2]
        argv.slice!(i, 1)
      else
        i += 1
      end
    end
    values
  end

  def utf8(str)
    str.dup.force_encoding(Encoding::UTF_8)
  end

  # --note values as bullets: multi-line values split, leading "-", "*" or "•" dropped.
  def clean_notes(notes)
    notes.flat_map { |n| n.split("\n") }
         .map { |n| n.strip.sub(/\A[-*•]\s*/, "") }
         .reject(&:empty?)
  end

  # patch|minor|major bump `current`, an explicit X.Y[.Z] replaces it; nil for anything else.
  def next_version(current, arg)
    return arg if arg =~ /\A\d+\.\d+(\.\d+)?\z/

    major, minor, patch = current.split(".").map(&:to_i)
    patch ||= 0
    case arg
    when "major" then "#{major + 1}.0.0"
    when "minor" then "#{major}.#{minor + 1}.0"
    when "patch", nil then "#{major}.#{minor}.#{patch + 1}"
    end
  end

  # --- ios/project.yml targets --------------------------------------------------
  #
  # Both app targets carry MARKETING_VERSION and CURRENT_PROJECT_VERSION, and each release
  # script must touch only its own: a whole-file substitution would bump the other app too.

  # [before, section, after]: the section is the "  <target>:" line and every line under it
  # that is blank or indented deeper.
  def split_target(yml, target)
    m = yml.match(/^  #{Regexp.escape(target)}:\n(?:(?:    .*|[ \t]*)\n)*/)
    raise "no #{target} target in ios/project.yml" unless m

    [m.pre_match, m[0], m.post_match]
  end

  # [MARKETING_VERSION, CURRENT_PROJECT_VERSION] of one target.
  def target_versions(yml, target)
    section = split_target(yml, target)[1]
    version = section[/^\s*MARKETING_VERSION:\s*"?([\d.]+)"?/, 1]
    build = section[/^\s*CURRENT_PROJECT_VERSION:\s*"?(\d+)"?/, 1]
    raise "#{target} has no MARKETING_VERSION or CURRENT_PROJECT_VERSION" unless version && build

    [version, build]
  end

  def set_target_versions(yml, target, version:, build:)
    before, section, after = split_target(yml, target)
    section = section.sub(/^(\s*MARKETING_VERSION:\s*)"?[\d.]+"?/) { "#{Regexp.last_match(1)}\"#{version}\"" }
    section = section.sub(/^(\s*CURRENT_PROJECT_VERSION:\s*)"?\d+"?/) { "#{Regexp.last_match(1)}\"#{build}\"" }
    "#{before}#{section}#{after}"
  end

  # --- release notes ------------------------------------------------------------

  # Commit subjects since the newest tag matching `tag_glob`, minus `noise`, at most 8.
  def notes_from_git(repo, tag_glob:, noise:)
    last = `git -C #{repo.shellescape} describe --tags --abbrev=0 --match #{tag_glob.shellescape} 2>/dev/null`.strip
    range = last.empty? ? "HEAD -n 20" : "#{last.shellescape}..HEAD"
    subjects = `git -C #{repo.shellescape} log --no-merges --pretty=%s #{range}`.lines.map(&:strip)
    subjects.reject { |s| s.empty? || s =~ noise }.uniq.first(8)
  end

  def release_notes_text(version, summary:, bullets:)
    headline = summary || (bullets.empty? ? "Release #{version}." : "What's new in #{version}:")
    lines = [headline]
    lines << "" unless bullets.empty?
    lines.concat(bullets.map { |b| "• #{b}" })
    lines.join("\n")
  end

  # --- change log (ios/Sources/ClaudioCore/Changelog.swift) --------------------

  CHANGELOG_MARKERS = /\/\/ CHANGELOG-JSON-START\n(.*?)\n\/\/ CHANGELOG-JSON-END\n/m

  # The JSON array ChangeLogView reads at runtime (ClaudioCore's Changelog.all), out of the
  # raw Swift string literal it is embedded in so no bundled resource or network fetch is
  # needed to show it.
  def read_changelog(path)
    block = File.read(path)[CHANGELOG_MARKERS, 1]
    raise "no changelog JSON block in #{path}" unless block

    # First line opens the raw string literal (`private let embeddedJSON = #"""`), last line
    # closes it (`"""#`); only what's between is JSON.
    JSON.parse(block.lines[1..-2].join)
  end

  def write_changelog(path, entries)
    json = JSON.pretty_generate(entries)
    replacement = "// CHANGELOG-JSON-START\n" \
                  "private let embeddedJSON = \#\"\"\"\n#{json}\n\"\"\"\#\n" \
                  "// CHANGELOG-JSON-END\n"
    File.write(path, File.read(path).sub(CHANGELOG_MARKERS, replacement))
  end

  # Adds one release's notes to `path`'s embedded JSON (ChangeLogView's data), newest first
  # within `platform`, trimmed to `limit` so neither the committed file nor the sheet grows
  # without bound. A re-run for the same version (e.g. after `./deploy` dies later in the
  # script and is retried) replaces that entry instead of duplicating it.
  def append_changelog_entry(path, platform:, version:, build:, date:, notes:, limit: 50)
    entries = read_changelog(path)
    mine, others = entries.partition { |e| e["platform"] == platform }
    mine.reject! { |e| e["version"] == version }
    mine.unshift(
      "platform" => platform, "version" => version, "build" => build, "date" => date, "notes" => notes
    )
    write_changelog(path, others + mine.first(limit))
  end

  # --- push -----------------------------------------------------------------------

  # git-sync may push the commit before we do, which makes our push fail with nothing left to
  # push. That still counts: what matters is that the remote has our HEAD.
  def push_branch(branch, remote:, chdir:)
    cmd = "git push #{remote} #{branch.shellescape} --tags"
    puts "    $ #{cmd}"
    return if system(cmd, chdir: chdir)

    local = `git -C #{chdir.shellescape} rev-parse HEAD`.strip
    pushed = `git -C #{chdir.shellescape} ls-remote #{remote} refs/heads/#{branch}`.split.first.to_s
    unless !local.empty? && local == pushed
      IpaBuilder.die("command failed: #{cmd} (remote is at #{pushed.empty? ? 'nothing' : pushed[0, 7]}, " \
                     "we are at #{local[0, 7]})")
    end

    puts IpaBuilder.green("    remote already at #{local[0, 7]} — pushed already; continuing")
  end
end
