#!/usr/bin/env python3
import importlib.util
from pathlib import Path
import unittest

spec=importlib.util.spec_from_file_location("contracts",Path(__file__).with_name("ci-contracts.py"))
contracts=importlib.util.module_from_spec(spec)
spec.loader.exec_module(contracts)


class ContractOutcomeTests(unittest.TestCase):
    def test_reusable_ci_omitted_repetitions_skip_the_optional_job(self):
        workflow = Path(__file__).resolve().parents[1].joinpath(".github/workflows/ci.yml").read_text()
        contracts.verify_repeat_workflow(workflow)
        # Exercise the checked GitHub condition for both the inherited dispatch
        # event and ordinary push/PR runs; explicit manual repetitions still run.
        import re
        condition = re.search(r"  integration-repeat:\n(?:    #.*\n)*    if: (.+)", workflow).group(1)
        for event, count, expected in (("workflow_dispatch", "", False),
                ("workflow_dispatch", "1", False), ("workflow_dispatch", "20", True),
                ("push", "", False), ("pull_request", "20", False)):
            expression = condition.replace("github.event_name", repr(event)).replace("inputs.flake_repetitions", repr(count))
            expression = expression.replace("&&", "and").replace("||", "or")
            with self.subTest(event=event, count=count):
                self.assertEqual(eval(expression, {"__builtins__": {}}), expected)

    def test_workflow_contract_rejects_the_original_empty_input_regression(self):
        workflow = Path(__file__).resolve().parents[1].joinpath(".github/workflows/ci.yml").read_text()
        mutations = (
            workflow.replace("(inputs.flake_repetitions || '1') != '1'", "inputs.flake_repetitions != '1'"),
            workflow.replace("REPETITIONS: ${{ inputs.flake_repetitions || '1' }}", "REPETITIONS: ${{ inputs.flake_repetitions }}"),
        )
        for mutation in mutations:
            with self.subTest(workflow=mutation), self.assertRaises(ValueError):
                contracts.verify_repeat_workflow(mutation)

    def test_all_seven_original_contract_names_are_required(self):
        names=[n for group in contracts.SUITES.values() for n in group]
        self.assertEqual(set(names), {
            "TestAgentActionsSDK", "TestPageExportApplications", "TestWhiteboardSharedExport",
            "TestPaletteAgentToPage", "TestShoppingComparisonAgentToPage",
            "TestDatabaseNativeBridgeAndProductionUI", "TestRealSSHOverviewTemplateParser",
        })
        self.assertEqual(len(names),7)
        events=[dict(Test=n,Action="pass") for n in names]
        self.assertEqual(set(contracts.verify(events,names,0)),set(names))

    def test_missing_skipped_duplicate_and_failed_cases_cannot_pass(self):
        cases=[([],0),([dict(Test="TestA",Action="skip")],0),
               ([dict(Test="TestA",Action="pass")]*2,0),
               ([dict(Test="TestA",Action="pass")],1),
               ([dict(Test="TestA",Action="fail")],0)]
        for events,code in cases:
            with self.subTest(events=events,code=code),self.assertRaises(ValueError):
                contracts.verify(events,["TestA"],code)

    def test_repetitions_require_every_execution_and_reject_any_failure(self):
        events=[dict(Test="TestA", Action="pass") for _ in range(20)]
        self.assertEqual(contracts.verify(events,["TestA"],0,20),{"TestA":"pass"})
        for bad in (events[:-1],events+events[:1],
                    [dict(Test="TestA",Action="fail")]+events[1:],
                    [dict(Test="TestA",Action="skip")]+events[1:]):
            with self.subTest(events=bad),self.assertRaises(ValueError):
                contracts.verify(bad,["TestA"],0,20)

    def test_subtest_or_package_failure_cannot_hide_behind_top_level_pass(self):
        for name in ("TestA/subcase",None):
            with self.subTest(name=name),self.assertRaises(ValueError):
                contracts.verify([dict(Test="TestA",Action="pass"),dict(Test=name,Package="example",Action="fail")],["TestA"],0)


if __name__=="__main__":unittest.main()
