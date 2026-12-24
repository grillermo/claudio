import SwiftUI
import ClaudioCore

/// The range picker and the app, project, agent and model chips. Each chip is a menu with "All".
struct StatisticsFilterBar: View {
    @Environment(InboxStore.self) private var store
    @Bindable var model: StatisticsModel

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Picker("Range", selection: $model.filters.range) {
                ForEach(StatsRange.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)

            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 8) {
                    chip("App", value: model.filters.app, options: store.apps.map(\.app).sorted()) { model.selectApp($0) }
                    if model.filters.app != nil, !model.projects.isEmpty {
                        chip("Project", value: model.projects.first { $0.id == model.filters.projectID }?.title,
                             options: model.projects.map(\.title)) { title in
                            model.filters.projectID = model.projects.first { $0.title == title }?.id
                        }
                    }
                    chip("Agent", value: model.filters.agent.map(StatsFormat.agentName), options: StatsFilters.agents.map(StatsFormat.agentName)) { name in
                        model.filters.agent = StatsFilters.agents.first { StatsFormat.agentName($0) == name }
                    }
                    chip("Model", value: model.filters.model, options: model.knownModels) { model.filters.model = $0 }
                    if model.filters.hasFilters {
                        Button("Clear") { model.filters = model.filters.cleared() }
                            .font(.footnote)
                    }
                }
            }
        }
        .listRowInsets(EdgeInsets(top: 8, leading: 16, bottom: 8, trailing: 16))
    }

    private func chip(_ title: String, value: String?, options: [String], select: @escaping (String?) -> Void) -> some View {
        Menu {
            Button("All") { select(nil) }
            ForEach(options, id: \.self) { option in
                Button {
                    select(option)
                } label: {
                    if option == value { Label(option, systemImage: "checkmark") } else { Text(option) }
                }
            }
        } label: {
            HStack(spacing: 4) {
                Text(value ?? title)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(.footnote)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(value == nil ? Color.secondary.opacity(0.15) : Color.accentColor.opacity(0.25), in: Capsule())
        }
        .disabled(options.isEmpty)
    }
}
