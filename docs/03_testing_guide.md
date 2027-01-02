# テスト方針

## 概要

本ドキュメントは`arc`のテスト戦略と方針を定義します。

## テストカバレッジ戦略

### 現在のアプローチ

プロジェクトは最も重要でテスト可能なコンポーネントに焦点を当てる:

#### 1. GetColumnsメソッドのテスト（主要フォーカス）

- カラムヘッダーが正しく定義されていることをテスト
- Value関数がResourceから正しくデータを抽出することをテスト
- データ変換ロジックを検証
- 高価値/労力比

#### 2. ヘルパー関数のテスト

- `internal/aws/helpers`のユーティリティ関数をテスト
- データ抽出とフォーマットに重要

#### 3. HTMLビューアーのブラウザテスト

- `internal/exporter/html_browser_test.go`が、生成した`index.html`をヘッドレスのChromiumで開き、検索、並べ替え、詳細パネルなどの操作を確認
- `chromium`がない環境ではskipし、`CI`が設定されている環境では失敗にする

### なぜCollectメソッドをテストしないのか

`Collect`メソッドは、全コレクターを網羅する単体テストは書いていません。理由:

1. **薄いAWS APIラッパー**: CollectメソッドはAWS SDK呼び出しの薄いラッパーで、ビジネスロジックが少ない
2. **高いメンテナンスコスト**: 30以上のコレクターに対してインターフェースとモックを作成すると、大きなメンテナンスコストが発生
3. **AWS SDKは既にテスト済み**: AWS SDK v2はAWSによって徹底的にテストされている

ただし、ページング、部分失敗の記録、グローバルサービスのリージョン判定など、固定したい動作がある`Collect`はテストします。AWSには接続せず、偽の応答を使います。

- `failures_test.go`: `aws.Config`の`HTTPClient`を差し替えて応答を返す（`newJSONTargetConfig`など）
- `batch_test.go` / `ecs_test.go` / `route53_test.go`: テスト用の応答でAPI呼び出し結果を再現
- `collect_global_skip_test.go`: グローバルサービスが`us-east-1`以外を対象外にすることを確認

実際のAWSに対する確認は、実際の認証情報を使った手動テストで行います。

## テスト構造

各コレクターは以下のテストを持つべき:

```go
func TestXXXCollector_Basic(t *testing.T) {
    collector := &XXXCollector{}
    assert.Equal(t, "xxx", collector.Name())
    assert.True(t, collector.ShouldSort()) // or False depending on collector
}

func TestXXXCollector_GetColumns(t *testing.T) {
    collector := &XXXCollector{}
    columns := collector.GetColumns()

    // Test 1: Verify column headers
    expectedHeaders := []string{
        "Category", "SubCategory1", "SubCategory2", "Name", "Region", "ARN",
        // ... other columns
    }

    assert.Len(t, columns, len(expectedHeaders))
    for i, column := range columns {
        assert.Equal(t, expectedHeaders[i], column.Header)
    }

    // Test 2: Verify Value functions with sample resource
    sampleResource := Resource{
        Category:       "Security",
        SubCategory1:   "XXX",
        SubCategory2:   "YYY",
        Name:           "test-resource",
        Region:         "us-east-1",
        ARN:            "arn:aws:xxx:us-east-1:123456789012:resource/test",
        RawData: map[string]interface{}{
            "Field1": "value1",
            "Field2": "value2",
            // ... test data
        },
    }

    expectedValues := []string{
        "Security", "XXX", "YYY", "test-resource", "us-east-1",
        "arn:aws:xxx:us-east-1:123456789012:resource/test",
        "value1", "value2",
        // ... expected extracted values
    }

    for i, column := range columns {
        assert.Equal(t, expectedValues[i], column.Value(sampleResource),
            "Column %d (%s) value mismatch", i, column.Header)
    }
}
```

## カバレッジ目標

現在の値は`go test -cover ./...`で確認します。

- **フォーカスエリア**:
  - ✅ GetColumnsメソッド: 十分にカバー
  - 🎯 ヘルパー関数（`internal/aws/helpers`）の拡充
  - 🎯 メインエントリポイント（`cmd/arc`）の拡充

週次のワークフロー`on-ci-go-mutation`がミューテーションテストを実行します（しきい値90、下回っても警告のみ）。

## ベストプラクティス

1. **データ抽出ロジックをテスト**: AWS APIレスポンスを変換するValue関数に焦点を当てる
2. **現実的なテストデータを使用**: サンプルリソースは実際のAWSレスポンスを模倣すべき
3. **エッジケースをテスト**: 空値、欠落フィールド、特殊文字
4. **一貫性を維持**: 確立されたテストパターンを全コレクターで踏襲
