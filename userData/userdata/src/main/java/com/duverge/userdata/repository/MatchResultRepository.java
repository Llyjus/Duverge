package com.duverge.userdata.repository;

import java.util.List;

import org.springframework.data.jpa.repository.JpaRepository;

import com.duverge.userdata.entity.MatchResult;

public interface MatchResultRepository extends JpaRepository<MatchResult, Long> {
    List<MatchResult> findByCompletionIdOrInstanceId(String completionId, String instanceId);
}
