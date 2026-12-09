package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/lightsail"
	"github.com/aws/aws-sdk-go-v2/service/lightsail/types"
)

type cloudNode struct {
	ip       string
	location string
	quota    *quotaInfo
}

func (a *app) collectAWS(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	regions := make(map[string][]nodeSpec)
	for _, node := range a.cfg.Nodes {
		regions[node.Region] = append(regions[node.Region], node)
	}
	var sdk aws.Config
	var initialized bool
	for {
		if !initialized {
			var err error
			sdk, err = awsconfig.LoadDefaultConfig(ctx)
			if err != nil {
				log.Printf("初始化 AWS 凭证链: %v", err)
			}
			initialized = err == nil
		}
		var refreshErr error
		if initialized {
			for region, nodes := range regions {
				client := lightsail.NewFromConfig(sdk, func(options *lightsail.Options) { options.Region = region })
				refresh, cancel := context.WithTimeout(ctx, 40*time.Second)
				values, err := readRegion(refresh, client, region, nodes, time.Now())
				cancel()
				refreshErr = errors.Join(refreshErr, err)
				a.mu.Lock()
				for id, value := range values {
					if value.quota == nil {
						value.quota = a.cloud[id].quota
					}
					a.cloud[id] = value
				}
				a.mu.Unlock()
			}
		}
		a.mu.Lock()
		switch {
		case !initialized:
			a.awsMessage = "等待 AWS 凭证配置。"
		case refreshErr != nil:
			a.awsMessage = "部分 AWS 指标未同步，余额以上次成功查询为准。"
		default:
			a.awsMessage = ""
		}
		a.mu.Unlock()
		if refreshErr != nil && ctx.Err() == nil {
			log.Printf("同步 Lightsail: %v", refreshErr)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type lightsailReader interface {
	GetInstances(context.Context, *lightsail.GetInstancesInput, ...func(*lightsail.Options)) (*lightsail.GetInstancesOutput, error)
	GetInstanceMetricData(context.Context, *lightsail.GetInstanceMetricDataInput, ...func(*lightsail.Options)) (*lightsail.GetInstanceMetricDataOutput, error)
}

func listInstances(ctx context.Context, client lightsailReader, region string) (map[string]types.Instance, error) {
	instances := map[string]types.Instance{}
	input := &lightsail.GetInstancesInput{}
	tokens := map[string]bool{}
	for {
		page, err := client.GetInstances(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("%s 获取实例: %w", region, err)
		}
		for _, instance := range page.Instances {
			instances[aws.ToString(instance.Name)] = instance
		}
		token := aws.ToString(page.NextPageToken)
		if token == "" {
			break
		}
		if tokens[token] {
			return nil, fmt.Errorf("%s 的实例列表重复返回分页标记", region)
		}
		tokens[token] = true
		input.PageToken = page.NextPageToken
	}
	return instances, nil
}

func readRegion(ctx context.Context, client lightsailReader, region string, specs []nodeSpec, now time.Time) (map[string]cloudNode, error) {
	instances, err := listInstances(ctx, client, region)
	if err != nil {
		return nil, err
	}
	utc := now.UTC()
	start := time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 1, 0)
	values := make(map[string]cloudNode, len(specs))
	quotas := map[string]*quotaInfo{}
	var resultErr error
	for _, spec := range specs {
		instance, ok := instances[spec.Instance]
		if !ok {
			resultErr = errors.Join(resultErr, fmt.Errorf("%s 未找到实例 %s", region, spec.Instance))
			continue
		}
		bundle := poolBundle(aws.ToString(instance.BundleId))
		location := region
		if instance.Location != nil && aws.ToString(instance.Location.AvailabilityZone) != "" {
			location = aws.ToString(instance.Location.AvailabilityZone)
		}
		if label := regionLabel(region); label != "" {
			location = label
		}
		value := cloudNode{ip: aws.ToString(instance.PublicIpAddress), location: location}
		if bundle == "" {
			values[spec.ID] = value
			resultErr = errors.Join(resultErr, fmt.Errorf("%s 未返回套餐", spec.Instance))
			continue
		}
		quota, known := quotas[bundle]
		if !known {
			var err error
			quota, err = readPool(ctx, client, region, bundle, instances, start, end, utc)
			if err != nil {
				resultErr = errors.Join(resultErr, err)
			}
			quotas[bundle] = quota
		}
		value.quota = quota
		values[spec.ID] = value
	}
	return values, resultErr
}

func poolBundle(bundle string) string {
	// AWS pools IPv4 and IPv6 variants of the same Lightsail plan and region.
	return strings.ReplaceAll(bundle, "_ipv6_", "_")
}

func regionLabel(region string) string {
	switch region {
	case "us-east-1":
		return "美国弗吉尼亚"
	case "us-west-2":
		return "美国俄勒冈"
	case "ap-southeast-1":
		return "新加坡"
	case "ap-northeast-1":
		return "日本东京"
	case "ap-east-1":
		return "中国香港"
	default:
		return ""
	}
}

func readPool(ctx context.Context, client lightsailReader, region, bundle string, instances map[string]types.Instance, start, end, now time.Time) (*quotaInfo, error) {
	quota := &quotaInfo{Pool: region + "/" + bundle, End: end, UpdatedAt: now}
	members := 0
	for name, instance := range instances {
		if poolBundle(aws.ToString(instance.BundleId)) != bundle {
			continue
		}
		members++
		if instance.Networking == nil || instance.Networking.MonthlyTransfer == nil || aws.ToInt32(instance.Networking.MonthlyTransfer.GbPerMonthAllocated) <= 0 {
			return nil, fmt.Errorf("%s 未返回每月流量额度", name)
		}
		quota.Allocated += int64(aws.ToInt32(instance.Networking.MonthlyTransfer.GbPerMonthAllocated)) * 1_000_000_000
		inbound, err := sumMetric(ctx, client, name, types.InstanceMetricNameNetworkIn, start, now)
		if err != nil {
			return nil, fmt.Errorf("%s NetworkIn: %w", name, err)
		}
		outbound, err := sumMetric(ctx, client, name, types.InstanceMetricNameNetworkOut, start, now)
		if err != nil {
			return nil, fmt.Errorf("%s NetworkOut: %w", name, err)
		}
		quota.Inbound += inbound
		quota.Outbound += outbound
	}
	quota.Used = quota.Inbound + quota.Outbound
	quota.Shared = members > 1
	return quota, nil
}

func sumMetric(ctx context.Context, client lightsailReader, instance string, metric types.InstanceMetricName, start, end time.Time) (int64, error) {
	output, err := client.GetInstanceMetricData(ctx, &lightsail.GetInstanceMetricDataInput{
		InstanceName: aws.String(instance), MetricName: metric, StartTime: &start, EndTime: &end,
		Period: aws.Int32(3600), Unit: types.MetricUnitBytes, Statistics: []types.MetricStatistic{types.MetricStatisticSum},
	})
	if err != nil {
		return 0, err
	}
	var total float64
	points := map[int64]float64{}
	for _, point := range output.MetricData {
		if point.Timestamp == nil || point.Sum == nil || point.Timestamp.Before(start) || !point.Timestamp.Before(end) {
			continue
		}
		points[point.Timestamp.Unix()] = *point.Sum
	}
	if len(points) == 0 {
		return 0, errors.New("本月暂未返回使用量指标")
	}
	for _, value := range points {
		if value > 0 {
			total += value
		}
	}
	return int64(total), nil
}
