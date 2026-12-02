import Foundation
import MycoAPI

/// A file picked for a new project, read already.
public struct ProjectFile: Identifiable, Sendable, Hashable {
    public var id: String
    public var name: String
    public var data: Data
    public var contentType: String

    public init(id: String = UUID().uuidString, name: String, data: Data, contentType: String) {
        self.id = id
        self.name = name
        self.data = data
        self.contentType = contentType
    }

    /// Over what a project takes.
    public var tooBig: Bool { data.count > NewConversation.maxProjectFile }
}

/// Starting a project (the desktop app's NewProjectForm): its name, what
/// it is for, and its files, put in once it exists.
public enum ProjectStart {
    /// Makes the project, under an address made from its name. An address
    /// taken already gets other random letters, once.
    public static func create(title: String, goal: String, hub: any HubAPI) async throws -> Project {
        let name = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let aim = goal.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            return try await hub.createProject(name: NewConversation.projectAddress(title: name), title: name, goal: aim.isEmpty ? nil : aim)
        } catch let error as HubError where error.error == "conflict" {
            return try await hub.createProject(name: NewConversation.projectAddress(title: name), title: name, goal: aim.isEmpty ? nil : aim)
        }
    }

    /// Puts files in a project one after another; answers those that did
    /// not go, with why the last one did not.
    public static func upload(
        _ files: [ProjectFile], to project: String, hub: any HubAPI, progress: @MainActor (Int, Int) -> Void = { _, _ in }
    ) async -> (failed: [ProjectFile], why: Failure?) {
        var failed: [ProjectFile] = []
        var why: Failure?
        for (index, file) in files.enumerated() {
            await progress(index + 1, files.count)
            do {
                try await hub.uploadProjectFile(file.data, name: file.name, contentType: file.contentType, to: project)
            } catch {
                failed.append(file)
                why = Failure.of(error)
            }
        }
        return (failed, why)
    }
}
